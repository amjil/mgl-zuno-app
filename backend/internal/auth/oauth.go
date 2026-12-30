package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mgl-zuno-app/internal/events"
	"mgl-zuno-app/internal/storageclient"
	"mgl-zuno-app/internal/user"
)

const (
	SessionCookieName = "zuno_session"
	OAuthStateCookie  = "zuno_oauth_state"
	SessionTTL        = 30 * 24 * time.Hour
)

type OAuthConfig struct {
	InternalBaseURL string
	PublicBaseURL   string
	ClientID        string
	ClientSecret    string
	RedirectURI     string
	FrontendURL     string
	SessionSecret   string
	SecureCookie    bool
	AdminUserIDs    []uuid.UUID
	AdminChecker    func(ctx context.Context, accessToken string) bool
	Storage         storageclient.Client
	Publisher       *events.Publisher
}

type SessionUser struct {
	UserID         uuid.UUID  `json:"user_id"`
	Username       string     `json:"username"`
	DisplayName    string     `json:"display_name"`
	Bio            string     `json:"bio"`
	AvatarFileID   *uuid.UUID `json:"avatar_file_id,omitempty"`
	AvatarURL      string     `json:"avatar_url,omitempty"`
	CoverFileID    *uuid.UUID `json:"cover_file_id,omitempty"`
	CoverURL       string     `json:"cover_url,omitempty"`
	Website        string     `json:"website,omitempty"`
	Location       string     `json:"location,omitempty"`
	IsPrivate      bool       `json:"is_private"`
	Status         string     `json:"status"`
	FollowerCount  int64      `json:"follower_count"`
	FollowingCount int64      `json:"following_count"`
	PostCount      int64      `json:"post_count"`
	CreatedAt      time.Time  `json:"created_at"`
	IsAdmin        bool       `json:"is_admin,omitempty"`
}

type SessionResponse struct {
	User        SessionUser `json:"user"`
	AccessToken string      `json:"access_token"`
	ExpiresAt   time.Time   `json:"expires_at"`
}

type refreshCall struct {
	done      chan struct{}
	accessTok string
	expiresAt time.Time
	err       error
}

type OAuthHandler struct {
	db         *pgxpool.Pool
	cfg        OAuthConfig
	encKey     []byte
	httpClient *http.Client

	refreshMu     sync.Mutex
	refreshFlight map[string]*refreshCall
}

func NewOAuthHandler(db *pgxpool.Pool, cfg OAuthConfig) *OAuthHandler {
	sum := sha256.Sum256([]byte(cfg.SessionSecret))
	return &OAuthHandler{
		db:            db,
		cfg:           cfg,
		encKey:        sum[:],
		httpClient:    &http.Client{Timeout: 8 * time.Second},
		refreshFlight: make(map[string]*refreshCall),
	}
}

type pkceCookiePayload struct {
	State    string `json:"s"`
	Verifier string `json:"v"`
	Next     string `json:"n"`
}

func (h *OAuthHandler) HandleLogin(w http.ResponseWriter, r *http.Request) {
	state := randomURLToken(24)
	verifier := randomURLToken(48)
	next := sanitizeNext(r.URL.Query().Get("next"))

	cookieRaw, _ := json.Marshal(pkceCookiePayload{State: state, Verifier: verifier, Next: next})
	cookieEnc, err := encryptAESGCM(h.encKey, string(cookieRaw))
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to start login")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     OAuthStateCookie,
		Value:    cookieEnc,
		Path:     "/",
		HttpOnly: true,
		Secure:   h.cfg.SecureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})

	challengeSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", h.cfg.ClientID)
	q.Set("redirect_uri", h.cfg.RedirectURI)
	q.Set("scope", "openid profile email offline_access")
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")

	http.Redirect(w, r, h.cfg.PublicBaseURL+"/oauth/authorize?"+q.Encode(), http.StatusFound)
}

func (h *OAuthHandler) HandleCallback(w http.ResponseWriter, r *http.Request) {
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		http.Redirect(w, r, h.cfg.FrontendURL+"/?auth_error="+url.QueryEscape(errParam), http.StatusSeeOther)
		return
	}

	stateCookie, err := r.Cookie(OAuthStateCookie)
	if err != nil || stateCookie.Value == "" {
		writeAuthError(w, http.StatusBadRequest, "INVALID_OAUTH_STATE", "missing oauth state")
		return
	}
	clearCookie(w, OAuthStateCookie, h.cfg.SecureCookie)

	plainState, err := decryptAESGCM(h.encKey, stateCookie.Value)
	if err != nil {
		writeAuthError(w, http.StatusBadRequest, "INVALID_OAUTH_STATE", "invalid oauth state")
		return
	}
	var pkce pkceCookiePayload
	if err := json.Unmarshal([]byte(plainState), &pkce); err != nil || pkce.State != r.URL.Query().Get("state") {
		writeAuthError(w, http.StatusBadRequest, "INVALID_OAUTH_STATE", "state mismatch")
		return
	}

	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		writeAuthError(w, http.StatusBadRequest, "INVALID_REQUEST", "missing authorization code")
		return
	}

	tok, err := h.exchangeCode(r.Context(), code, pkce.Verifier)
	if err != nil {
		writeAuthError(w, http.StatusBadGateway, "UPSTREAM_ERROR", "token exchange failed")
		return
	}

	userID, username, displayName, err := h.fetchUserInfo(r.Context(), tok.AccessToken)
	if err != nil {
		writeAuthError(w, http.StatusBadGateway, "UPSTREAM_ERROR", "userinfo failed")
		return
	}

	if err := h.ensureLocalUser(r.Context(), userID, username, displayName); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to initialize profile")
		return
	}

	rawSession := randomURLToken(32)
	if err := h.saveSession(r.Context(), rawSession, userID, tok); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to save session")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    rawSession,
		Path:     "/",
		HttpOnly: true,
		Secure:   h.cfg.SecureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(SessionTTL.Seconds()),
	})

	http.Redirect(w, r, h.cfg.FrontendURL+sanitizeNext(pkce.Next), http.StatusSeeOther)
}

func (h *OAuthHandler) HandleSession(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" {
		writeAuthError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "not logged in")
		return
	}

	sessHash := sha256Hex(c.Value)
	var (
		user       SessionUser
		accessEnc  string
		refreshEnc string
		accessExp  time.Time
		sessionExp time.Time
	)
	err = h.db.QueryRow(r.Context(), `
		SELECT u.user_id, u.username, u.display_name, u.bio, u.avatar_file_id, u.cover_file_id,
		       u.website, u.location, u.is_private, u.status,
		       u.follower_count, u.following_count, u.post_count, u.created_at,
		       s.access_token_enc, s.refresh_token_enc, s.access_expires_at, s.session_expires_at
		FROM auth_sessions s
		JOIN users u ON u.user_id = s.user_id
		WHERE s.session_hash = $1
	`, sessHash).Scan(
		&user.UserID, &user.Username, &user.DisplayName, &user.Bio, &user.AvatarFileID, &user.CoverFileID,
		&user.Website, &user.Location, &user.IsPrivate, &user.Status,
		&user.FollowerCount, &user.FollowingCount, &user.PostCount, &user.CreatedAt,
		&accessEnc, &refreshEnc, &accessExp, &sessionExp,
	)
	if errors.Is(err, pgx.ErrNoRows) || time.Now().UTC().After(sessionExp) || user.Status != "active" {
		clearCookie(w, SessionCookieName, h.cfg.SecureCookie)
		writeAuthError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "session expired")
		return
	}
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal error")
		return
	}

	accessToken, err := decryptAESGCM(h.encKey, accessEnc)
	if err != nil {
		clearCookie(w, SessionCookieName, h.cfg.SecureCookie)
		writeAuthError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "invalid session")
		return
	}

	if time.Until(accessExp) < 2*time.Minute && refreshEnc != "" {
		if refreshToken, decErr := decryptAESGCM(h.encKey, refreshEnc); decErr == nil && refreshToken != "" {
			if newAccess, newExp, refErr := h.refreshSessionCoalesced(r.Context(), sessHash, refreshToken); refErr == nil {
				accessToken = newAccess
				accessExp = newExp
			}
		}
	}

	if time.Now().UTC().After(accessExp) {
		clearCookie(w, SessionCookieName, h.cfg.SecureCookie)
		writeAuthError(w, http.StatusUnauthorized, "SESSION_EXPIRED", "access token expired")
		return
	}

	for _, id := range h.cfg.AdminUserIDs {
		if id == user.UserID {
			user.IsAdmin = true
			break
		}
	}
	if !user.IsAdmin && h.cfg.AdminChecker != nil {
		user.IsAdmin = h.cfg.AdminChecker(r.Context(), accessToken)
	}

	if h.cfg.Storage != nil {
		if user.AvatarFileID != nil {
			user.AvatarURL = h.cfg.Storage.BuildImageURL(*user.AvatarFileID, "thumbnail", &user.UserID, false)
		}
		if user.CoverFileID != nil {
			user.CoverURL = h.cfg.Storage.BuildImageURL(*user.CoverFileID, "medium", &user.UserID, false)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"data": SessionResponse{
			User:        user,
			AccessToken: accessToken,
			ExpiresAt:   accessExp,
		},
		"error": nil,
	})
}

func (h *OAuthHandler) HandleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		_, _ = h.db.Exec(r.Context(), `DELETE FROM auth_sessions WHERE session_hash = $1`, sha256Hex(c.Value))
	}
	clearCookie(w, SessionCookieName, h.cfg.SecureCookie)
	w.WriteHeader(http.StatusNoContent)
}

func (h *OAuthHandler) RunCleanup(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	if interval <= 0 {
		interval = 6 * time.Hour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			sTag, err1 := h.db.Exec(runCtx, `DELETE FROM auth_sessions WHERE session_expires_at < NOW()`)
			cTag, err2 := h.db.Exec(runCtx, `DELETE FROM consumed_events WHERE consumed_at < NOW() - INTERVAL '30 days'`)
			oTag, err3 := h.db.Exec(runCtx, `DELETE FROM outbox_events WHERE published_at IS NOT NULL AND published_at < NOW() - INTERVAL '7 days'`)
			_, _ = h.db.Exec(runCtx, `DELETE FROM groups WHERE status = 'creating' AND created_at < NOW() - INTERVAL '5 minutes'`)
			cancel()

			if err1 != nil || err2 != nil || err3 != nil {
				if ctx.Err() == nil && logger != nil {
					logger.Error("periodic cleanup failed", "session_err", err1, "consumed_err", err2, "outbox_err", err3)
				}
				continue
			}
			if logger != nil && (sTag.RowsAffected() > 0 || cTag.RowsAffected() > 0 || oTag.RowsAffected() > 0) {
				logger.Info("periodic cleanup completed",
					"sessions_deleted", sTag.RowsAffected(),
					"consumed_deleted", cTag.RowsAffected(),
					"outbox_deleted", oTag.RowsAffected(),
				)
			}
		}
	}
}

func (h *OAuthHandler) refreshSessionCoalesced(ctx context.Context, sessHash, refreshToken string) (string, time.Time, error) {
	h.refreshMu.Lock()
	if inflight, ok := h.refreshFlight[sessHash]; ok {
		h.refreshMu.Unlock()
		select {
		case <-inflight.done:
			return inflight.accessTok, inflight.expiresAt, inflight.err
		case <-ctx.Done():
			return "", time.Time{}, ctx.Err()
		}
	}
	call := &refreshCall{done: make(chan struct{})}
	h.refreshFlight[sessHash] = call
	h.refreshMu.Unlock()

	defer func() {
		close(call.done)
		h.refreshMu.Lock()
		delete(h.refreshFlight, sessHash)
		h.refreshMu.Unlock()
	}()

	bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tok, err := h.refreshToken(bgCtx, refreshToken)
	if err != nil {
		call.err = err
		return "", time.Time{}, err
	}
	exp := tok.expiresAt()
	if err := h.updateSessionTokens(bgCtx, sessHash, tok); err != nil {
		call.err = err
		return "", time.Time{}, err
	}

	call.accessTok = tok.AccessToken
	call.expiresAt = exp
	return call.accessTok, call.expiresAt, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

func (t tokenResponse) expiresAt() time.Time {
	sec := t.ExpiresIn
	if sec <= 0 {
		sec = 3600
	}
	return time.Now().UTC().Add(time.Duration(sec) * time.Second)
}

func (h *OAuthHandler) exchangeCode(ctx context.Context, code, verifier string) (tokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", h.cfg.RedirectURI)
	form.Set("code_verifier", verifier)
	return h.postToken(ctx, form)
}

func (h *OAuthHandler) refreshToken(ctx context.Context, refresh string) (tokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refresh)
	return h.postToken(ctx, form)
}

func (h *OAuthHandler) postToken(ctx context.Context, form url.Values) (tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.cfg.InternalBaseURL+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(h.cfg.ClientID, h.cfg.ClientSecret)

	resp, err := h.httpClient.Do(req)
	if err != nil {
		return tokenResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return tokenResponse{}, fmt.Errorf("oauth token status %d", resp.StatusCode)
	}
	var tok tokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxIntrospectBodyBytes)).Decode(&tok); err != nil {
		return tokenResponse{}, err
	}
	if tok.AccessToken == "" {
		return tokenResponse{}, errors.New("empty access_token")
	}
	return tok, nil
}

func (h *OAuthHandler) fetchUserInfo(ctx context.Context, accessToken string) (uuid.UUID, string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.cfg.InternalBaseURL+"/oauth/userinfo", nil)
	if err != nil {
		return uuid.Nil, "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := h.httpClient.Do(req)
	if err != nil {
		return uuid.Nil, "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return uuid.Nil, "", "", fmt.Errorf("userinfo status %d", resp.StatusCode)
	}
	var raw struct {
		Sub               string `json:"sub"`
		PreferredUsername string `json:"preferred_username"`
		Name              string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxIntrospectBodyBytes)).Decode(&raw); err != nil {
		return uuid.Nil, "", "", err
	}
	uid, err := uuid.Parse(raw.Sub)
	if err != nil {
		return uuid.Nil, "", "", err
	}
	username := strings.TrimSpace(raw.PreferredUsername)
	if username == "" {
		username = "u_" + uid.String()[:8]
	}
	display := strings.TrimSpace(raw.Name)
	if display == "" {
		display = username
	}
	return uid, username, display, nil
}

// ensureLocalUser creates the Zuno profile on first login without overwriting user-edited bio/display_name.
func (h *OAuthHandler) ensureLocalUser(ctx context.Context, userID uuid.UUID, username, displayName string) error {
	tx, err := h.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE user_id = $1)`, userID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		if _, err := tx.Exec(ctx, `
			UPDATE users SET status = 'active', updated_at = NOW()
			WHERE user_id = $1 AND status <> 'active'
		`, userID); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}

	base := truncateRunes(strings.TrimSpace(username), 32)
	normBase := user.NormalizeUsername(base)
	if normBase == "" {
		base = "u_" + userID.String()[:8]
		normBase = user.NormalizeUsername(base)
	}
	display := truncateRunes(displayName, 100)
	finalUsername := base

	tag, err := tx.Exec(ctx, `
		INSERT INTO users (user_id, username, normalized_username, display_name, status)
		VALUES ($1, $2, $3, $4, 'active')
		ON CONFLICT (normalized_username) DO NOTHING
	`, userID, base, normBase, display)
	if err != nil {
		return err
	}

	created := tag.RowsAffected() > 0
	if !created {
		finalUsername = truncateRunes(base, 23) + "_" + userID.String()[:8]
		tag2, err := tx.Exec(ctx, `
			INSERT INTO users (user_id, username, normalized_username, display_name, status)
			VALUES ($1, $2, $3, $4, 'active')
			ON CONFLICT (user_id) DO NOTHING
		`, userID, finalUsername, user.NormalizeUsername(finalUsername), display)
		if err != nil {
			return err
		}
		created = tag2.RowsAffected() > 0
	}

	if created && h.cfg.Publisher != nil {
		if err := h.cfg.Publisher.Enqueue(ctx, tx, events.SubjectUserCreated, map[string]any{
			"user_id":      userID,
			"username":     finalUsername,
			"display_name": display,
		}); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if created && h.cfg.Publisher != nil {
		h.cfg.Publisher.Notify()
	}
	return nil
}

func (h *OAuthHandler) saveSession(ctx context.Context, rawSession string, userID uuid.UUID, tok tokenResponse) error {
	accEnc, err := encryptAESGCM(h.encKey, tok.AccessToken)
	if err != nil {
		return err
	}
	refEnc := ""
	if tok.RefreshToken != "" {
		refEnc, err = encryptAESGCM(h.encKey, tok.RefreshToken)
		if err != nil {
			return err
		}
	}
	_, err = h.db.Exec(ctx, `
		INSERT INTO auth_sessions (session_hash, user_id, access_token_enc, refresh_token_enc, access_expires_at, session_expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, sha256Hex(rawSession), userID, accEnc, refEnc, tok.expiresAt(), time.Now().UTC().Add(SessionTTL))
	return err
}

func (h *OAuthHandler) updateSessionTokens(ctx context.Context, sessHash string, tok tokenResponse) error {
	accEnc, err := encryptAESGCM(h.encKey, tok.AccessToken)
	if err != nil {
		return err
	}
	if tok.RefreshToken != "" {
		refEnc, err := encryptAESGCM(h.encKey, tok.RefreshToken)
		if err != nil {
			return err
		}
		_, err = h.db.Exec(ctx, `
			UPDATE auth_sessions
			SET access_token_enc = $2, refresh_token_enc = $3, access_expires_at = $4, updated_at = NOW()
			WHERE session_hash = $1
		`, sessHash, accEnc, refEnc, tok.expiresAt())
		return err
	}
	_, err = h.db.Exec(ctx, `
		UPDATE auth_sessions
		SET access_token_enc = $2, access_expires_at = $3, updated_at = NOW()
		WHERE session_hash = $1
	`, sessHash, accEnc, tok.expiresAt())
	return err
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func encryptAESGCM(key []byte, plaintext string) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plaintext), nil)), nil
}

func decryptAESGCM(key []byte, encoded string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func randomURLToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func sanitizeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return "/"
	}
	return next
}

func clearCookie(w http.ResponseWriter, name string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}
