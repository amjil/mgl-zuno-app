package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	maxIntrospectCacheEntries = 10000
	maxIntrospectBodyBytes    = 64 << 10
	maxRevokedEntries         = 10000
)

var errUnauthorized = errors.New("unauthorized")

type userCtxKey struct{}
type adminCtxKey struct{}

type cachedToken struct {
	UserID         uuid.UUID
	IsAdmin        bool
	CacheExpiresAt time.Time
	TokenExpiresAt time.Time
}

type Verifier struct {
	baseURL      string
	clientID     string
	clientSecret string
	cacheTTL     time.Duration
	adminIDs     map[uuid.UUID]struct{}
	httpClient   *http.Client

	mu        sync.Mutex
	cache     map[string]cachedToken
	revokedAt map[uuid.UUID]time.Time
}

func NewVerifier(baseURL, clientID, clientSecret string, cacheTTL time.Duration, adminUserIDs []uuid.UUID) *Verifier {
	if cacheTTL <= 0 {
		cacheTTL = 30 * time.Second
	}
	admins := make(map[uuid.UUID]struct{}, len(adminUserIDs))
	for _, id := range adminUserIDs {
		if id != uuid.Nil {
			admins[id] = struct{}{}
		}
	}
	return &Verifier{
		baseURL:      strings.TrimRight(baseURL, "/"),
		clientID:     clientID,
		clientSecret: clientSecret,
		cacheTTL:     cacheTTL,
		adminIDs:     admins,
		httpClient:   &http.Client{Timeout: 5 * time.Second},
		cache:        make(map[string]cachedToken),
		revokedAt:    make(map[uuid.UUID]time.Time),
	}
}

// RequireAuth rejects requests without a valid Amjil ID Bearer token.
func (v *Verifier) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, ok := extractBearer(r)
		if !ok {
			writeAuthError(w, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
			return
		}
		uid, isAdmin, err := v.VerifyToken(r.Context(), tok)
		if err != nil {
			writeAuthError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid or expired token")
			return
		}
		ctx := withPrincipal(r.Context(), uid, isAdmin)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// OptionalAuth attaches the authenticated viewer when a valid Bearer token is present,
// and allows unauthenticated guests through for public profiles/posts/explore endpoints.
func (v *Verifier) OptionalAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tok, ok := extractBearer(r); ok {
			if uid, isAdmin, err := v.VerifyToken(r.Context(), tok); err == nil {
				r = r.WithContext(withPrincipal(r.Context(), uid, isAdmin))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// RequireAdmin enforces platform administrator authorization for moderation APIs.
func (v *Verifier) RequireAdmin(next http.Handler) http.Handler {
	return v.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsAdminFromContext(r.Context()) {
			writeAuthError(w, http.StatusForbidden, "FORBIDDEN", "administrator privileges required")
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func withPrincipal(ctx context.Context, uid uuid.UUID, isAdmin bool) context.Context {
	ctx = context.WithValue(ctx, userCtxKey{}, uid)
	return context.WithValue(ctx, adminCtxKey{}, isAdmin)
}

func UserIDFromContext(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(userCtxKey{}).(uuid.UUID)
	return id, ok && id != uuid.Nil
}

func IsAdminFromContext(ctx context.Context) bool {
	isAdmin, _ := ctx.Value(adminCtxKey{}).(bool)
	return isAdmin
}

func (v *Verifier) InvalidateUser(userID uuid.UUID) {
	if userID == uuid.Nil {
		return
	}
	now := time.Now().UTC()
	v.mu.Lock()
	defer v.mu.Unlock()

	if len(v.revokedAt) >= maxRevokedEntries {
		cutoff := now.Add(-2 * v.cacheTTL)
		for uid, ts := range v.revokedAt {
			if ts.Before(cutoff) {
				delete(v.revokedAt, uid)
			}
		}
	}
	v.revokedAt[userID] = now

	for k, entry := range v.cache {
		if entry.UserID == userID {
			delete(v.cache, k)
		}
	}
}

func (v *Verifier) VerifyToken(ctx context.Context, rawToken string) (uuid.UUID, bool, error) {
	key := sha256Hex(rawToken)
	startedAt := time.Now().UTC()

	v.mu.Lock()
	if entry, ok := v.cache[key]; ok {
		if startedAt.Before(entry.CacheExpiresAt) && (entry.TokenExpiresAt.IsZero() || startedAt.Before(entry.TokenExpiresAt)) {
			v.mu.Unlock()
			return entry.UserID, entry.IsAdmin, nil
		}
		delete(v.cache, key)
	}
	v.mu.Unlock()

	form := url.Values{}
	form.Set("token", rawToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.baseURL+"/oauth/introspect", strings.NewReader(form.Encode()))
	if err != nil {
		return uuid.Nil, false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(v.clientID, v.clientSecret)

	resp, err := v.httpClient.Do(req)
	if err != nil {
		return uuid.Nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return uuid.Nil, false, errUnauthorized
	}

	var payload struct {
		Active bool     `json:"active"`
		Sub    string   `json:"sub"`
		Exp    int64    `json:"exp"`
		Role   string   `json:"role"`
		Roles  []string `json:"roles"`
	}
	limited := io.LimitReader(resp.Body, maxIntrospectBodyBytes)
	if err := json.NewDecoder(limited).Decode(&payload); err != nil || !payload.Active {
		return uuid.Nil, false, errUnauthorized
	}
	uid, err := uuid.Parse(payload.Sub)
	if err != nil {
		return uuid.Nil, false, err
	}

	now := time.Now().UTC()
	var tokenExp time.Time
	cacheExp := now.Add(v.cacheTTL)
	if payload.Exp > 0 {
		tokenExp = time.Unix(payload.Exp, 0).UTC()
		if !tokenExp.After(now) {
			return uuid.Nil, false, errUnauthorized
		}
		if tokenExp.Before(cacheExp) {
			cacheExp = tokenExp
		}
	}

	_, isAdmin := v.adminIDs[uid]
	if !isAdmin {
		isAdmin = hasAdminRole(payload.Role, payload.Roles)
	}

	v.mu.Lock()
	if revAt, ok := v.revokedAt[uid]; ok && !revAt.Before(startedAt) {
		v.mu.Unlock()
		return uuid.Nil, false, errUnauthorized
	}
	if cacheExp.After(now) {
		if len(v.cache) >= maxIntrospectCacheEntries {
			for k, entry := range v.cache {
				if !now.Before(entry.CacheExpiresAt) {
					delete(v.cache, k)
				}
			}
			if len(v.cache) >= maxIntrospectCacheEntries {
				clear(v.cache)
			}
		}
		v.cache[key] = cachedToken{
			UserID:         uid,
			IsAdmin:        isAdmin,
			CacheExpiresAt: cacheExp,
			TokenExpiresAt: tokenExp,
		}
	}
	v.mu.Unlock()

	return uid, isAdmin, nil
}

func extractBearer(r *http.Request) (string, bool) {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(raw, "Bearer ") {
		return "", false
	}
	tok := strings.TrimSpace(strings.TrimPrefix(raw, "Bearer "))
	return tok, tok != ""
}

func hasAdminRole(role string, roles []string) bool {
	check := func(r string) bool {
		switch strings.ToLower(strings.TrimSpace(r)) {
		case "admin", "super_admin", "platform_admin":
			return true
		default:
			return false
		}
	}
	if check(role) {
		return true
	}
	for _, r := range roles {
		if check(r) {
			return true
		}
	}
	return false
}

func writeAuthError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"data": nil,
		"error": map[string]string{
			"code":    code,
			"message": msg,
		},
	})
}
