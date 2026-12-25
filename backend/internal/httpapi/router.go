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
	"mgl-zuno-app/internal/group"
	"mgl-zuno-app/internal/messagingauthz"
	"mgl-zuno-app/internal/post"
	"mgl-zuno-app/internal/pushclient"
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
	msgAuthz  *messagingauthz.Service
	groupSvc  *group.Service
	pushCli   *pushclient.Client
}

func NewRouter(
	db DBPinger,
	oauthH *auth.OAuthHandler,
	verifier *auth.Verifier,
	userSvc *user.Service,
	socialSvc *social.Service,
	postSvc *post.Service,
	msgAuthz *messagingauthz.Service,
	groupSvc *group.Service,
	pushCli *pushclient.Client,
	allowedOrigins []string,
) http.Handler {
	s := &Server{
		db:        db,
		oauthH:    oauthH,
		verifier:  verifier,
		userSvc:   userSvc,
		socialSvc: socialSvc,
		postSvc:   postSvc,
		msgAuthz:  msgAuthz,
		groupSvc:  groupSvc,
		pushCli:   pushCli,
	}

	readLimiter := NewRateLimiter(30, 60)
	writeLimiter := NewRateLimiter(5, 15)
	searchLimiter := NewRateLimiter(10, 20)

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

			r.With(readLimiter.Middleware).Get("/users/me/blocks", s.handleListBlocks)
			r.With(writeLimiter.Middleware).Post("/users/{user}/block", s.handleBlockUser)
			r.With(writeLimiter.Middleware).Delete("/users/{user}/block", s.handleUnblockUser)

			r.With(readLimiter.Middleware).Get("/users/me/mutes", s.handleListMutes)
			r.With(writeLimiter.Middleware).Post("/users/{user}/mute", s.handleMuteUser)
			r.With(writeLimiter.Middleware).Delete("/users/{user}/mute", s.handleUnmuteUser)

			r.With(readLimiter.Middleware).Get("/bookmarks", s.handleListBookmarks)
			r.With(writeLimiter.Middleware).Post("/posts/{post_id}/bookmark", s.handleBookmarkPost)
			r.With(writeLimiter.Middleware).Delete("/posts/{post_id}/bookmark", s.handleUnbookmarkPost)

			r.With(writeLimiter.Middleware).Post("/posts", s.handleCreatePost)
			r.With(writeLimiter.Middleware).Patch("/posts/{post_id}", s.handleUpdatePost)
			r.With(writeLimiter.Middleware).Delete("/posts/{post_id}", s.handleDeletePost)
			r.With(writeLimiter.Middleware).Post("/posts/{post_id}/replies", s.handleCreateReply)
			r.With(writeLimiter.Middleware).Post("/posts/{post_id}/like", s.handleLikePost)
			r.With(writeLimiter.Middleware).Delete("/posts/{post_id}/like", s.handleUnlikePost)
			r.With(writeLimiter.Middleware).Post("/posts/{post_id}/repost", s.handleRepost)
			r.With(writeLimiter.Middleware).Delete("/posts/{post_id}/repost", s.handleUnrepost)
			r.With(writeLimiter.Middleware).Post("/posts/{post_id}/quote", s.handleQuotePost)

			r.With(writeLimiter.Middleware).Post("/reports", s.handleCreateReport)

			r.With(readLimiter.Middleware).Get("/feeds/following", s.handleFollowingFeed)
			r.With(readLimiter.Middleware).Post("/messages/authz", s.handleMintMessagingAuthz)

			r.With(readLimiter.Middleware).Get("/groups/quota", s.handleGetGroupQuota)
			r.With(readLimiter.Middleware).Get("/groups", s.handleListMyGroups)
			r.With(writeLimiter.Middleware).Post("/groups", s.handleCreateGroup)
			r.With(writeLimiter.Middleware).Delete("/groups/{conversation_id}", s.handleDissolveGroup)

			r.With(readLimiter.Middleware).Get("/push/subscriptions", s.handleListPushSubscriptions)
			r.With(writeLimiter.Middleware).Post("/push/subscriptions", s.handleSavePushSubscription)
			r.With(writeLimiter.Middleware).Delete("/push/subscriptions", s.handleDeletePushSubscriptionByEndpoint)
			r.With(writeLimiter.Middleware).Delete("/push/subscriptions/{subscription_id}", s.handleDeletePushSubscriptionByID)
		})

		// Public-readable endpoints (OptionalAuth enriches viewer state & filters blocks)
		r.Group(func(r chi.Router) {
			r.Use(s.verifier.OptionalAuth)
			r.Use(readLimiter.Middleware)

			r.Get("/push/vapid-key", s.handleGetVAPIDKey)
			r.Get("/users/suggested", s.handleSuggestedUsers)
			r.Get("/users/{user}", s.handleGetUser)
			r.Get("/users/{user}/posts", s.handleListUserPosts)
			r.Get("/users/{user}/followers", s.handleListFollowers)
			r.Get("/users/{user}/following", s.handleListFollowing)

			r.Get("/posts/{post_id}", s.handleGetPost)
			r.Get("/posts/{post_id}/replies", s.handleListReplies)

			r.Get("/feeds/explore", s.handleExploreFeed)

			r.Get("/hashtags/trending", s.handleTrendingHashtags)
			r.Get("/hashtags/{name}", s.handleGetHashtag)
			r.Get("/hashtags/{name}/posts", s.handleListHashtagPosts)

			r.With(searchLimiter.Middleware).Get("/search/users", s.handleSearchUsers)
			r.With(searchLimiter.Middleware).Get("/search/posts", s.handleSearchPosts)
			r.With(searchLimiter.Middleware).Get("/search/hashtags", s.handleSearchHashtags)
		})

		// Platform admin moderation endpoints
		r.Group(func(r chi.Router) {
			r.Use(s.verifier.RequireAdmin)
			r.Use(readLimiter.Middleware)

			r.Get("/admin/reports", s.handleAdminListReports)
			r.Patch("/admin/reports/{report_id}", s.handleAdminResolveReport)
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

func (s *Server) handleMintMessagingAuthz(w http.ResponseWriter, r *http.Request) {
	if s.msgAuthz == nil || !s.msgAuthz.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "MESSAGING_DISABLED", "direct messaging is not configured")
		return
	}
	uid, _ := auth.UserIDFromContext(r.Context())
	var req messagingauthz.MintInput
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	rawAuth := strings.TrimSpace(r.Header.Get("Authorization"))
	bearerToken := strings.TrimSpace(strings.TrimPrefix(rawAuth, "Bearer "))

	res, err := s.msgAuthz.Mint(r.Context(), uid, bearerToken, req)
	if err != nil {
		switch {
		case errors.Is(err, messagingauthz.ErrInvalidInput):
			writeError(w, http.StatusBadRequest, "INVALID_INPUT", err.Error())
		case errors.Is(err, messagingauthz.ErrForbidden):
			writeError(w, http.StatusForbidden, "FORBIDDEN", err.Error())
		case errors.Is(err, messagingauthz.ErrNotFound):
			writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to issue messaging authz")
		}
		return
	}
	writeData(w, http.StatusOK, res)
}

func (s *Server) handleGetGroupQuota(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	q, err := s.groupSvc.GetQuota(r.Context(), uid)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, q)
}

func (s *Server) handleListMyGroups(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	items, err := s.groupSvc.ListCreatedBy(r.Context(), uid)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, items)
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	var req group.CreateInput
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	bearer := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer "))
	created, err := s.groupSvc.Create(r.Context(), uid, bearer, req)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusCreated, created)
}

func (s *Server) handleDissolveGroup(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	convID, err := uuid.Parse(chi.URLParam(r, "conversation_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid conversation_id")
		return
	}
	bearer := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer "))
	if err := s.groupSvc.Dissolve(r.Context(), uid, convID, bearer); err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"dissolved": true})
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
	q := r.URL.Query()
	res, err := s.postSvc.ExploreFeedSorted(r.Context(), viewer, q.Get("sort"), q.Get("window"), limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleRepost(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	postID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	count, err := s.postSvc.Repost(r.Context(), uid, postID)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"reposted":     true,
		"repost_count": count,
	})
}

func (s *Server) handleUnrepost(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	postID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	count, err := s.postSvc.Unrepost(r.Context(), uid, postID)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"reposted":     false,
		"repost_count": count,
	})
}

func (s *Server) handleQuotePost(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	targetID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	var req post.CreateInput
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	req.QuotePostID = &targetID
	req.IdempotencyKey = r.Header.Get("Idempotency-Key")

	quoted, created, err := s.postSvc.Create(r.Context(), uid, req)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}
	writeData(w, status, quoted)
}

func (s *Server) handleTrendingHashtags(w http.ResponseWriter, r *http.Request) {
	limit := 10
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 30 {
			limit = n
		}
	}
	items, err := s.postSvc.TrendingHashtags(r.Context(), limit)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, items)
}

func (s *Server) handleGetHashtag(w http.ResponseWriter, r *http.Request) {
	tag, err := s.postSvc.GetHashtag(r.Context(), chi.URLParam(r, "name"))
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, tag)
}

func (s *Server) handleListHashtagPosts(w http.ResponseWriter, r *http.Request) {
	viewer := optionalViewerID(r)
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.postSvc.ListHashtagPosts(r.Context(), viewer, chi.URLParam(r, "name"), limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleSearchUsers(w http.ResponseWriter, r *http.Request) {
	viewer := optionalViewerID(r)
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.userSvc.Search(r.Context(), viewer, r.URL.Query().Get("q"), limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleSearchPosts(w http.ResponseWriter, r *http.Request) {
	viewer := optionalViewerID(r)
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	filter := post.SearchPostsFilter{
		Query:    q.Get("q"),
		Author:   q.Get("author"),
		HasMedia: strings.EqualFold(q.Get("has_media"), "true") || q.Get("has_media") == "1",
		Limit:    limit,
		Cursor:   cursor,
	}
	if raw := strings.TrimSpace(q.Get("after")); raw != "" {
		ts, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_INPUT", "after must be RFC3339")
			return
		}
		filter.After = &ts
	}
	if raw := strings.TrimSpace(q.Get("before")); raw != "" {
		ts, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_INPUT", "before must be RFC3339")
			return
		}
		filter.Before = &ts
	}

	res, err := s.postSvc.SearchPostsFiltered(r.Context(), viewer, filter)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleSuggestedUsers(w http.ResponseWriter, r *http.Request) {
	viewer := optionalViewerID(r)
	limit := 8
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 20 {
			limit = n
		}
	}
	items, err := s.userSvc.SuggestUsers(r.Context(), viewer, limit)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, items)
}

func (s *Server) handleMuteUser(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	targetID, err := s.userSvc.ResolveUserID(r.Context(), chi.URLParam(r, "user"))
	if err != nil {
		handleDomainError(w, err)
		return
	}
	if err := s.socialSvc.Mute(r.Context(), uid, targetID); err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"muted": true})
}

func (s *Server) handleUnmuteUser(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	targetID, err := s.userSvc.ResolveUserID(r.Context(), chi.URLParam(r, "user"))
	if err != nil {
		handleDomainError(w, err)
		return
	}
	if err := s.socialSvc.Unmute(r.Context(), uid, targetID); err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"muted": false})
}

func (s *Server) handleListMutes(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.socialSvc.ListMutes(r.Context(), uid, limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleBookmarkPost(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	postID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	if err := s.postSvc.Bookmark(r.Context(), uid, postID); err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"bookmarked": true})
}

func (s *Server) handleUnbookmarkPost(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	postID, err := uuid.Parse(chi.URLParam(r, "post_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid post_id")
		return
	}
	if err := s.postSvc.Unbookmark(r.Context(), uid, postID); err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"bookmarked": false})
}

func (s *Server) handleListBookmarks(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.postSvc.ListBookmarks(r.Context(), uid, limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleSearchHashtags(w http.ResponseWriter, r *http.Request) {
	limit, _, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	items, err := s.postSvc.SearchHashtags(r.Context(), r.URL.Query().Get("q"), limit)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, items)
}

func (s *Server) handleBlockUser(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	targetID, err := s.userSvc.ResolveUserID(r.Context(), chi.URLParam(r, "user"))
	if err != nil {
		handleDomainError(w, err)
		return
	}
	if err := s.socialSvc.Block(r.Context(), uid, targetID); err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"blocked": true})
}

func (s *Server) handleUnblockUser(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	targetID, err := s.userSvc.ResolveUserID(r.Context(), chi.URLParam(r, "user"))
	if err != nil {
		handleDomainError(w, err)
		return
	}
	if err := s.socialSvc.Unblock(r.Context(), uid, targetID); err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"blocked": false})
}

func (s *Server) handleListBlocks(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.socialSvc.ListBlocks(r.Context(), uid, limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleCreateReport(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserIDFromContext(r.Context())
	var req social.CreateReportInput
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	rep, err := s.socialSvc.CreateReport(r.Context(), uid, req)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusCreated, rep)
}

func (s *Server) handleAdminListReports(w http.ResponseWriter, r *http.Request) {
	limit, cursor, ok := parsePageParams(w, r)
	if !ok {
		return
	}
	res, err := s.socialSvc.ListReports(r.Context(), r.URL.Query().Get("status"), limit, cursor)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writePaginated(w, http.StatusOK, res.Items, res.NextCursor, res.HasMore)
}

func (s *Server) handleAdminResolveReport(w http.ResponseWriter, r *http.Request) {
	reportID, err := uuid.Parse(chi.URLParam(r, "report_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid report_id")
		return
	}
	var req social.ResolveReportInput
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	rep, err := s.socialSvc.ResolveReport(r.Context(), reportID, req)
	if err != nil {
		handleDomainError(w, err)
		return
	}
	writeData(w, http.StatusOK, rep)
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
		errors.Is(err, user.ErrInvalidCursor),
		errors.Is(err, social.ErrInvalidInput),
		errors.Is(err, social.ErrInvalidCursor),
		errors.Is(err, post.ErrInvalidInput),
		errors.Is(err, post.ErrInvalidCursor):
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", err.Error())
	case errors.Is(err, post.ErrSearchTimeout):
		writeError(w, http.StatusGatewayTimeout, "SEARCH_TIMEOUT", err.Error())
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
	case errors.Is(err, group.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", err.Error())
	case errors.Is(err, group.ErrQuotaExceeded):
		writeError(w, http.StatusForbidden, "GROUP_QUOTA_EXCEEDED", err.Error())
	case errors.Is(err, group.ErrMemberLimitExceeded):
		writeError(w, http.StatusUnprocessableEntity, "MEMBER_LIMIT_EXCEEDED", err.Error())
	case errors.Is(err, group.ErrGroupNotEmpty):
		writeError(w, http.StatusConflict, "GROUP_NOT_EMPTY", err.Error())
	case errors.Is(err, group.ErrForbidden):
		writeError(w, http.StatusForbidden, "FORBIDDEN", err.Error())
	case errors.Is(err, group.ErrNotFound):
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", err.Error())
	case errors.Is(err, group.ErrMessagingUnavailable):
		writeError(w, http.StatusServiceUnavailable, "MESSAGING_UNAVAILABLE", err.Error())
	default:
		slog.Error("zuno api internal error", "error", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
	}
}

func (s *Server) handleGetVAPIDKey(w http.ResponseWriter, r *http.Request) {
	if s.pushCli == nil || !s.pushCli.Enabled() {
		writeData(w, http.StatusOK, map[string]any{"enabled": false, "public_key": ""})
		return
	}
	pubKey, enabled, err := s.pushCli.GetVAPIDPublicKey(r.Context())
	if err != nil {
		// Degrade gracefully if mgl-push is temporarily unreachable
		writeData(w, http.StatusOK, map[string]any{"enabled": false, "public_key": ""})
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"enabled":    enabled,
		"public_key": pubKey,
	})
}

func (s *Server) handleListPushSubscriptions(w http.ResponseWriter, r *http.Request) {
	if s.pushCli == nil || !s.pushCli.Enabled() {
		writeData(w, http.StatusOK, []pushclient.SubscriptionSummary{})
		return
	}
	uid, _ := auth.UserIDFromContext(r.Context())
	items, err := s.pushCli.ListSubscriptions(r.Context(), uid)
	if err != nil {
		handlePushError(w, err)
		return
	}
	writeData(w, http.StatusOK, items)
}

func (s *Server) handleSavePushSubscription(w http.ResponseWriter, r *http.Request) {
	if s.pushCli == nil || !s.pushCli.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "PUSH_DISABLED", "web push service is not configured")
		return
	}
	uid, _ := auth.UserIDFromContext(r.Context())
	var req pushclient.RegisterSubscriptionInput
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	res, err := s.pushCli.RegisterSubscription(r.Context(), uid, req)
	if err != nil {
		handlePushError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"id":         res.ID,
		"status":     res.Status,
		"subscribed": true,
	})
}

func (s *Server) handleDeletePushSubscriptionByEndpoint(w http.ResponseWriter, r *http.Request) {
	if s.pushCli == nil || !s.pushCli.Enabled() {
		writeData(w, http.StatusOK, map[string]bool{"subscribed": false})
		return
	}
	uid, _ := auth.UserIDFromContext(r.Context())
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	if err := s.pushCli.DeleteSubscriptionByEndpoint(r.Context(), uid, req.Endpoint); err != nil {
		handlePushError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"subscribed": false})
}

func (s *Server) handleDeletePushSubscriptionByID(w http.ResponseWriter, r *http.Request) {
	if s.pushCli == nil || !s.pushCli.Enabled() {
		writeData(w, http.StatusOK, map[string]bool{"subscribed": false})
		return
	}
	uid, _ := auth.UserIDFromContext(r.Context())
	subID, err := uuid.Parse(chi.URLParam(r, "subscription_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "invalid subscription_id")
		return
	}
	if err := s.pushCli.DeleteSubscriptionByID(r.Context(), uid, subID); err != nil {
		handlePushError(w, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"subscribed": false})
}

func handlePushError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pushclient.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", err.Error())
	case errors.Is(err, pushclient.ErrForbidden):
		writeError(w, http.StatusForbidden, "FORBIDDEN", err.Error())
	case errors.Is(err, pushclient.ErrNotFound):
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", err.Error())
	default:
		writeError(w, http.StatusServiceUnavailable, "PUSH_UNAVAILABLE", "push service unavailable")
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
