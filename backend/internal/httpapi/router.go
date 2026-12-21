package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"mgl-zuno-app/internal/auth"
	"mgl-zuno-app/internal/post"
	"mgl-zuno-app/internal/social"
	"mgl-zuno-app/internal/user"
)

type DBPinger interface {
	Ping(ctx context.Context) error
}

type Server struct {
	db        DBPinger
	oauthH    *auth.OAuthHandler
	verifier  *auth.Verifier
	userSvc   *user.Service
	socialSvc *social.Service
	postSvc   *post.Service
}

func NewRouter(
	db DBPinger,
	oauthH *auth.OAuthHandler,
	verifier *auth.Verifier,
	userSvc *user.Service,
	socialSvc *social.Service,
	postSvc *post.Service,
	allowedOrigins []string,
) http.Handler {
	s := &Server{
		db:        db,
		oauthH:    oauthH,
		verifier:  verifier,
		userSvc:   userSvc,
		socialSvc: socialSvc,
		postSvc:   postSvc,
	}

	readLimiter := NewRateLimiter(30, 60)
	writeLimiter := NewRateLimiter(5, 15)

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(corsMiddleware(allowedOrigins))

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		writeData(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/ready", s.handleReady)

	// BFF OAuth2 browser login & session endpoints
	r.Get("/auth/login", s.oauthH.HandleLogin)
	r.Get("/auth/mgl/callback", s.oauthH.HandleCallback)
	r.Get("/api/v1/auth/session", s.oauthH.HandleSession)
	r.Post("/api/v1/auth/logout", s.oauthH.HandleLogout)

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(middleware.Timeout(15 * time.Second))

		// Authenticated endpoints (require Amjil ID Bearer token)
		r.Group(func(r chi.Router) {
			r.Use(s.verifier.RequireAuth)

			r.With(readLimiter.Middleware).Get("/users/me", s.handleGetMe)
			r.With(writeLimiter.Middleware).Patch("/users/me", s.handleUpdateMe)

			r.With(writeLimiter.Middleware).Post("/users/{user}/follow", s.handleFollow)
			r.With(writeLimiter.Middleware).Delete("/users/{user}/follow", s.handleUnfollow)

			r.With(writeLimiter.Middleware).Post("/posts", s.handleCreatePost)
			r.With(writeLimiter.Middleware).Patch("/posts/{post_id}", s.handleUpdatePost)
			r.With(writeLimiter.Middleware).Delete("/posts/{post_id}", s.handleDeletePost)
			r.With(writeLimiter.Middleware).Post("/posts/{post_id}/replies", s.handleCreateReply)
			r.With(writeLimiter.Middleware).Post("/posts/{post_id}/like", s.handleLikePost)
			r.With(writeLimiter.Middleware).Delete("/posts/{post_id}/like", s.handleUnlikePost)

			r.With(readLimiter.Middleware).Get("/feeds/following", s.handleFollowingFeed)
		})

		// Public-readable endpoints (OptionalAuth enriches viewer state & filters blocks)
		r.Group(func(r chi.Router) {
			r.Use(s.verifier.OptionalAuth)
			r.Use(readLimiter.Middleware)

			r.Get("/users/{user}", s.handleGetUser)
			r.Get("/users/{user}/posts", s.handleListUserPosts)
			r.Get("/users/{user}/followers", s.handleListFollowers)
			r.Get("/users/{user}/following", s.handleListFollowing)

			r.Get("/posts/{post_id}", s.handleGetPost)
			r.Get("/posts/{post_id}/replies", s.handleListReplies)

			r.Get("/feeds/explore", s.handleExploreFeed)
		})
	})

	return r
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if s.db != nil {
		if err := s.db.Ping(ctx); err != nil {
			writeError(w, http.StatusServiceUnavailable, "DB_UNAVAILABLE", "database unavailable")
			return
		}
	}
	writeData(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) handleGetMe(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	profile, err := s.userSvc.GetMe(r.Context(), uid)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, profile)
}

func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	var req user.UpdateProfileInput
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	profile, err := s.userSvc.UpdateMe(r.Context(), uid, req)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, profile)
}

func (s *Server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	viewer := optionalViewerID(r)
	profile, err := s.userSvc.GetByIdentifier(r.Context(), viewer, chi.URLParam(r, "user"))
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, profile)
}

func (s *Server) handleListUserPosts(w http.ResponseWriter, r *http.Request) {
	viewer := optionalViewerID(r)
	targetID, err := s.userSvc.ResolveUserID(r.Context(), chi.URLParam(r, "user"))
	if err != nil {
		handleDomainError(w, err)
		return
	}
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.postSvc.ListByAuthor(r.Context(), viewer, targetID, limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleFollow(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	targetID, err := s.userSvc.ResolveUserID(r.Context(), chi.URLParam(r, "user"))
	if err != nil {
		handleDomainError(w, err)
		return
	}
	created, err := s.socialSvc.Follow(r.Context(), uid, targetID)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"following": true,
		"created":   created,
	})
}

func (s *Server) handleUnfollow(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	targetID, err := s.userSvc.ResolveUserID(r.Context(), chi.URLParam(r, "user"))
	if err != nil {
		handleDomainError(w, err)
		return
	}
	removed, err := s.socialSvc.Unfollow(r.Context(), uid, targetID)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"following": false,
		"removed":   removed,
	})
}

func (s *Server) handleListFollowers(w http.ResponseWriter, r *http.Request) {
	viewer := optionalViewerID(r)
	targetID, err := s.userSvc.ResolveUserID(r.Context(), chi.URLParam(r, "user"))
	if err != nil {
		handleDomainError(w, err)
		return
	}
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.socialSvc.ListFollowers(r.Context(), viewer, targetID, limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleListFollowing(w http.ResponseWriter, r *http.Request) {
	viewer := optionalViewerID(r)
	targetID, err := s.userSvc.ResolveUserID(r.Context(), chi.URLParam(r, "user"))
	if err != nil {
		handleDomainError(w, err)
		return
	}
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.socialSvc.ListFollowing(r.Context(), viewer, targetID, limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleCreatePost(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	var req post.CreateInput
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	req.IdempotencyKey = r.Header.Get("Idempotency-Key")

	createdPost, created, err := s.postSvc.Create(r.Context(), uid, req)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}
	writeData(w, status, createdPost)
}

func (s *Server) handleGetPost(w http.ResponseWriter, r *http.Request) {
	viewer := optionalViewerID(r)
	postID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	p, err := s.postSvc.Get(r.Context(), viewer, postID)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, p)
}

func (s *Server) handleUpdatePost(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	postID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	var req post.UpdateInput
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	updated, err := s.postSvc.Update(r.Context(), uid, postID, req)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, updated)
}

func (s *Server) handleDeletePost(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	postID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	if err := s.postSvc.Delete(r.Context(), uid, postID); err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleCreateReply(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	parentID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	var req post.CreateInput
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	req.ReplyToPostID = &parentID
	req.IdempotencyKey = r.Header.Get("Idempotency-Key")

	replyPost, created, err := s.postSvc.Create(r.Context(), uid, req)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}
	writeData(w, status, replyPost)
}

func (s *Server) handleListReplies(w http.ResponseWriter, r *http.Request) {
	viewer := optionalViewerID(r)
	postID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.postSvc.ListReplies(r.Context(), viewer, postID, limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleLikePost(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	postID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	likeCount, err := s.postSvc.Like(r.Context(), uid, postID)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"liked":      true,
		"like_count": likeCount,
	})
}

func (s *Server) handleUnlikePost(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	postID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	likeCount, err := s.postSvc.Unlike(r.Context(), uid, postID)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"liked":      false,
		"like_count": likeCount,
	})
}

func (s *Server) handleFollowingFeed(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.postSvc.FollowingFeed(r.Context(), uid, limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleExploreFeed(w http.ResponseWriter, r *http.Request) {
	viewer := optionalViewerID(r)
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.postSvc.ExploreFeed(r.Context(), viewer, limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func optionalViewerID(r *http.Request) *uuid.UUID {
	if uid, ok := auth.UserIDFromContext(r.Context()); ok {
		return &uid
	}
	return nil
}

func parsePageParams(w http.ResponseWriter, r *http.Request) (int, string, bool) {
	q := r.URL.Query()
	limit := post.DefaultPageLimit
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > post.MaxPageLimit {
			writeError(w, http.StatusBadRequest, "INVALID_LIMIT", "limit must be between 1 and 50")
			return 0, "", false
		}
		limit = n
	}
	return limit, strings.TrimSpace(q.Get("cursor")), true
}

func handleDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, user.ErrInvalidInput),
		errors.Is(err, social.ErrInvalidInput),
		errors.Is(err, social.ErrInvalidCursor),
		errors.Is(err, post.ErrInvalidInput),
		errors.Is(err, post.ErrInvalidCursor):
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", err.Error())
	case errors.Is(err, user.ErrInvalidMedia),
		errors.Is(err, post.ErrInvalidMedia):
		writeError(w, http.StatusForbidden, "INVALID_MEDIA", err.Error())
	case errors.Is(err, social.ErrForbidden),
		errors.Is(err, post.ErrForbidden):
		writeError(w, http.StatusForbidden, "FORBIDDEN", err.Error())
	case errors.Is(err, user.ErrNotFound),
		errors.Is(err, social.ErrNotFound),
		errors.Is(err, post.ErrNotFound):
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", err.Error())
	case errors.Is(err, user.ErrUsernameTaken):
		writeError(w, http.StatusConflict, "USERNAME_TAKEN", err.Error())
	case errors.Is(err, user.ErrStorageUnavailable),
		errors.Is(err, post.ErrStorageUnavailable):
		writeError(w, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", err.Error())
	default:
		slog.Error("zuno api internal error", "error", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
	}
}

func corsMiddleware(allowed []string) func(http.Handler) http.Handler {
	exactAllowed := make(map[string]struct{}, len(allowed))
	for _, a := range allowed {
		o := strings.TrimRight(strings.TrimSpace(a), "/")
		if o != "" && o != "*" {
			exactAllowed[o] = struct{}{}
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}

			isPreflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
			w.Header().Add("Vary", "Origin")
			if isPreflight {
				w.Header().Add("Vary", "Access-Control-Request-Method")
				w.Header().Add("Vary", "Access-Control-Request-Headers")
			}

			if _, ok := exactAllowed[origin]; !ok {
				if isPreflight {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			if isPreflight {
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key")
				w.Header().Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
