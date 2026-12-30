package post

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"mgl-zuno-app/internal/events"
	"mgl-zuno-app/internal/storageclient"
)

var (
	ErrInvalidInput       = errors.New("invalid input")
	ErrForbidden          = errors.New("forbidden")
	ErrNotFound           = errors.New("post not found")
	ErrInvalidMedia       = errors.New("invalid or unauthorized media")
	ErrStorageUnavailable = errors.New("storage service unavailable")
)

type AuthorSummary struct {
	UserID       uuid.UUID  `json:"user_id"`
	Username     string     `json:"username"`
	DisplayName  string     `json:"display_name"`
	AvatarFileID *uuid.UUID `json:"avatar_file_id,omitempty"`
	AvatarURL    string     `json:"avatar_url,omitempty"`
}

type MediaItem struct {
	ID           uuid.UUID       `json:"id"`
	FileID       uuid.UUID       `json:"file_id"`
	DisplayOrder int             `json:"display_order"`
	AltText      string          `json:"alt_text,omitempty"`
	URL          string          `json:"url,omitempty"`
	ThumbnailURL string          `json:"thumbnail_url,omitempty"`
	Unavailable  bool            `json:"unavailable,omitempty"`
	Metadata     json.RawMessage `json:"metadata,omitempty"`
}

type ExternalRef struct {
	SourceApp       string `json:"source_app"`
	SourceContentID string `json:"source_content_id"`
	SourceURL       string `json:"source_url"`
	Title           string `json:"title,omitempty"`
	Excerpt         string `json:"excerpt,omitempty"`
}

type QuotedPost struct {
	PostID     uuid.UUID     `json:"post_id"`
	AuthorID   uuid.UUID     `json:"author_id"`
	Author     AuthorSummary `json:"author"`
	Content    string        `json:"content"`
	Visibility string        `json:"visibility"`
	Media      []MediaItem   `json:"media"`
	CreatedAt  time.Time     `json:"created_at"`
}

type Post struct {
	PostID           uuid.UUID      `json:"post_id"`
	AuthorID         uuid.UUID      `json:"author_id"`
	Author           AuthorSummary  `json:"author"`
	Content          string         `json:"content"`
	Visibility       string         `json:"visibility"`
	ReplyToPostID    *uuid.UUID     `json:"reply_to_post_id,omitempty"`
	RootPostID       *uuid.UUID     `json:"root_post_id,omitempty"`
	RootReplyID      *uuid.UUID     `json:"root_reply_id,omitempty"`
	ReplyToAuthor    *AuthorSummary `json:"reply_to_author,omitempty"`
	QuotePostID      *uuid.UUID     `json:"quote_post_id,omitempty"`
	QuotePost        *QuotedPost    `json:"quote_post,omitempty"`
	QuoteUnavailable bool           `json:"quote_unavailable,omitempty"`
	ExternalRef      *ExternalRef   `json:"external_ref,omitempty"`
	Media            []MediaItem    `json:"media"`
	ReplyCount       int64          `json:"reply_count"`
	LikeCount        int64          `json:"like_count"`
	RepostCount      int64          `json:"repost_count"`
	IsLiked          bool           `json:"is_liked"`
	IsReposted       bool           `json:"is_reposted"`
	IsBookmarked     bool           `json:"is_bookmarked"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

type MediaInput struct {
	FileID  uuid.UUID `json:"file_id"`
	AltText string    `json:"alt_text,omitempty"`
}

type CreateInput struct {
	Content        string       `json:"content"`
	Visibility     string       `json:"visibility,omitempty"`
	ReplyToPostID  *uuid.UUID   `json:"reply_to_post_id,omitempty"`
	QuotePostID    *uuid.UUID   `json:"quote_post_id,omitempty"`
	Media          []MediaInput `json:"media,omitempty"`
	ExternalRef    *ExternalRef `json:"external_ref,omitempty"`
	IdempotencyKey string       `json:"-"`
}

type UpdateInput struct {
	Content    *string `json:"content,omitempty"`
	Visibility *string `json:"visibility,omitempty"`
}

type PageResult struct {
	Items      []Post
	NextCursor string
	HasMore    bool
}

type Service struct {
	db      *pgxpool.Pool
	storage storageclient.Client
	pub     *events.Publisher
}

func NewService(db *pgxpool.Pool, storage storageclient.Client, pub *events.Publisher) *Service {
	return &Service{db: db, storage: storage, pub: pub}
}

// Create creates a new post or reply atomically with media attachment verification and Idempotency-Key deduplication.
func (s *Service) Create(ctx context.Context, authorID uuid.UUID, in CreateInput) (*Post, bool, error) {
	content := strings.TrimSpace(in.Content)
	if utf8.RuneCountInString(content) > MaxContentRunes {
		return nil, false, fmt.Errorf("%w: content exceeds %d characters", ErrInvalidInput, MaxContentRunes)
	}
	if len(in.Media) > MaxMediaPerPost {
		return nil, false, fmt.Errorf("%w: at most %d images allowed", ErrInvalidInput, MaxMediaPerPost)
	}
	extRef, err := validateExternalRef(in.ExternalRef)
	if err != nil {
		return nil, false, err
	}
	if content == "" && len(in.Media) == 0 && in.QuotePostID == nil && extRef == nil {
		return nil, false, fmt.Errorf("%w: content or media is required", ErrInvalidInput)
	}

	vis := strings.ToLower(strings.TrimSpace(in.Visibility))
	if vis == "" {
		vis = "public"
	}
	if vis != "public" && vis != "followers" {
		return nil, false, fmt.Errorf("%w: visibility must be public or followers", ErrInvalidInput)
	}

	clientPostID := strings.TrimSpace(in.IdempotencyKey)
	if len(clientPostID) > 128 {
		return nil, false, fmt.Errorf("%w: Idempotency-Key too long", ErrInvalidInput)
	}

	// Fast-path idempotency check before calling mgl-storage.
	if clientPostID != "" {
		if existingID, found, err := s.findExistingClientPost(ctx, authorID, clientPostID); err != nil {
			return nil, false, err
		} else if found {
			p, err := s.Get(ctx, &authorID, existingID)
			return p, false, err
		}
	}

	// Validate and verify attached images via mgl-storage outside the DB transaction.
	fileIDs := make([]uuid.UUID, 0, len(in.Media))
	seenFiles := make(map[uuid.UUID]struct{}, len(in.Media))
	for i := range in.Media {
		in.Media[i].AltText = strings.TrimSpace(in.Media[i].AltText)
		if utf8.RuneCountInString(in.Media[i].AltText) > MaxAltTextRunes {
			return nil, false, fmt.Errorf("%w: alt_text exceeds %d characters", ErrInvalidInput, MaxAltTextRunes)
		}
		if in.Media[i].FileID == uuid.Nil {
			return nil, false, ErrInvalidMedia
		}
		if _, dup := seenFiles[in.Media[i].FileID]; dup {
			return nil, false, fmt.Errorf("%w: duplicate media file_id", ErrInvalidInput)
		}
		seenFiles[in.Media[i].FileID] = struct{}{}
		fileIDs = append(fileIDs, in.Media[i].FileID)
	}

	var verifiedMeta map[uuid.UUID]storageclient.VerifiedMeta
	if len(fileIDs) > 0 {
		if s.storage == nil {
			return nil, false, ErrStorageUnavailable
		}
		verifyCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		var verifyErr error
		verifiedMeta, verifyErr = s.storage.VerifyImages(verifyCtx, authorID, fileIDs)
		cancel()
		if verifyErr != nil {
			if errors.Is(verifyErr, storageclient.ErrInvalidAttachment) {
				return nil, false, ErrInvalidMedia
			}
			return nil, false, ErrStorageUnavailable
		}
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)

	// Re-check idempotency inside transaction against concurrent retries.
	if clientPostID != "" {
		var existingID uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT post_id FROM posts
			WHERE author_id = $1 AND client_post_id = $2
		`, authorID, clientPostID).Scan(&existingID)
		if err == nil {
			_ = tx.Rollback(ctx)
			p, getErr := s.Get(ctx, &authorID, existingID)
			return p, false, getErr
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, false, err
		}
	}

	// Validate reply target exists, is visible to author, and is not blocked.
	var (
		rootPostID  *uuid.UUID
		rootReplyID *uuid.UUID
	)
	if in.ReplyToPostID != nil {
		if err := s.ensurePostInteractableTx(ctx, tx, authorID, *in.ReplyToPostID); err != nil {
			return nil, false, err
		}
		var (
			parentReplyTo   *uuid.UUID
			parentRootPost  *uuid.UUID
			parentRootReply *uuid.UUID
		)
		if err := tx.QueryRow(ctx, `
			SELECT reply_to_post_id, root_post_id, root_reply_id
			FROM posts
			WHERE post_id = $1 AND deleted_at IS NULL
		`, *in.ReplyToPostID).Scan(&parentReplyTo, &parentRootPost, &parentRootReply); err != nil {
			return nil, false, err
		}
		switch {
		case parentReplyTo == nil:
			// Reply to a top-level post -> first-level comment
			rp := *in.ReplyToPostID
			rootPostID = &rp
		case parentRootReply == nil:
			// Reply to a first-level comment -> nested reply, belonging to that first-level comment
			if parentRootPost != nil {
				rp := *parentRootPost
				rootPostID = &rp
			} else {
				rp := *parentReplyTo
				rootPostID = &rp
			}
			rr := *in.ReplyToPostID
			rootReplyID = &rr
		default:
			// Reply to a second-level or deeper comment -> flatten under the same first-level comment
			if parentRootPost != nil {
				rp := *parentRootPost
				rootPostID = &rp
			}
			rr := *parentRootReply
			rootReplyID = &rr
		}
	}
	if in.QuotePostID != nil {
		if err := s.ensurePostInteractableTx(ctx, tx, authorID, *in.QuotePostID); err != nil {
			return nil, false, err
		}
	}

	postID := uuid.New()
	searchText := buildPostSearchText(content, in.Media, extRef)
	var extJSON any
	if extRef != nil {
		raw, marshalErr := json.Marshal(extRef)
		if marshalErr != nil {
			return nil, false, marshalErr
		}
		extJSON = raw
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO posts (
			post_id, author_id, client_post_id, content, search_text,
			visibility, reply_to_post_id, root_post_id, root_reply_id, quote_post_id, external_ref
		)
		VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8, $9, $10, $11::jsonb)
	`, postID, authorID, clientPostID, content, searchText, vis, in.ReplyToPostID, rootPostID, rootReplyID, in.QuotePostID, extJSON)
	if err != nil {
		var pgErr *pgconn.PgError
		if clientPostID != "" && errors.As(err, &pgErr) && pgErr.Code == "23505" {
			_ = tx.Rollback(ctx)
			if existingID, found, findErr := s.findExistingClientPost(ctx, authorID, clientPostID); findErr == nil && found {
				p, getErr := s.Get(ctx, &authorID, existingID)
				return p, false, getErr
			}
		}
		return nil, false, err
	}

	for idx, m := range in.Media {
		metaJSON := json.RawMessage(`{}`)
		if verifiedMeta != nil {
			if vm, ok := verifiedMeta[m.FileID]; ok && vm.Metadata != nil {
				if raw, mErr := json.Marshal(vm.Metadata); mErr == nil {
					metaJSON = raw
				}
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO post_media (id, post_id, owner_id, file_id, display_order, alt_text, metadata)
			VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb)
		`, uuid.New(), postID, authorID, m.FileID, idx, m.AltText, string(metaJSON)); err != nil {
			return nil, false, err
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE users SET post_count = post_count + 1, updated_at = NOW()
		WHERE user_id = $1
	`, authorID); err != nil {
		return nil, false, err
	}

	if in.ReplyToPostID != nil {
		if err := adjustReplyCountsTx(ctx, tx, in.ReplyToPostID, rootPostID, rootReplyID, 1); err != nil {
			return nil, false, err
		}
	}

	if err := s.syncPostHashtagsTx(ctx, tx, postID, content); err != nil {
		return nil, false, err
	}
	mentionedIDs, err := s.syncPostMentionsTx(ctx, tx, authorID, postID, content)
	if err != nil {
		return nil, false, err
	}

	if in.QuotePostID != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE posts SET repost_count = repost_count + 1, updated_at = NOW()
			WHERE post_id = $1 AND deleted_at IS NULL
		`, *in.QuotePostID); err != nil {
			return nil, false, err
		}
	}

	pendingNotes, err := s.enqueueCreateEventsTx(ctx, tx, authorID, postID, vis, content, in, mentionedIDs)
	if err != nil {
		return nil, false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, false, err
	}
	s.flushNotifications(pendingNotes)

	p, err := s.Get(ctx, &authorID, postID)
	return p, true, err
}

func (s *Service) Get(ctx context.Context, viewerID *uuid.UUID, postID uuid.UUID) (*Post, error) {
	var viewerUUID uuid.UUID
	if viewerID != nil {
		viewerUUID = *viewerID
	}

	var p Post
	err := scanPostBase(s.db.QueryRow(ctx, `
		SELECT p.post_id, p.author_id, p.content, p.visibility, p.reply_to_post_id, p.quote_post_id, p.external_ref,
		       p.reply_count, p.like_count, p.repost_count, p.created_at, p.updated_at
		FROM posts p
		JOIN users u ON u.user_id = p.author_id
		WHERE p.post_id = $1
		  AND p.deleted_at IS NULL
		  AND u.status = 'active'
		  AND (
		      p.visibility = 'public'
		      OR p.author_id = $2
		      OR (
		          $2 <> '00000000-0000-0000-0000-000000000000'::uuid
		          AND p.visibility = 'followers'
		          AND EXISTS(SELECT 1 FROM follows f WHERE f.follower_id = $2 AND f.following_id = p.author_id)
		      )
		  )
		  AND (
		      $2 = '00000000-0000-0000-0000-000000000000'::uuid
		      OR NOT EXISTS(
		          SELECT 1 FROM user_blocks b
		          WHERE (b.blocker_id = $2 AND b.blocked_id = p.author_id)
		             OR (b.blocker_id = p.author_id AND b.blocked_id = $2)
		      )
		  )
	`, postID, viewerUUID), &p)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	posts := []Post{p}
	if err := s.hydratePosts(ctx, viewerID, posts); err != nil {
		return nil, err
	}
	return &posts[0], nil
}

func (s *Service) Update(ctx context.Context, authorID, postID uuid.UUID, in UpdateInput) (*Post, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var (
		ownerID    uuid.UUID
		curContent string
		curVis     string
	)
	var (
		quoteID *uuid.UUID
		extRaw  []byte
	)
	err = tx.QueryRow(ctx, `
		SELECT author_id, content, visibility, quote_post_id, external_ref
		FROM posts
		WHERE post_id = $1 AND deleted_at IS NULL
		FOR UPDATE
	`, postID).Scan(&ownerID, &curContent, &curVis, &quoteID, &extRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if ownerID != authorID {
		return nil, ErrForbidden
	}

	nextContent := curContent
	if in.Content != nil {
		c := strings.TrimSpace(*in.Content)
		if utf8.RuneCountInString(c) > MaxContentRunes {
			return nil, fmt.Errorf("%w: content exceeds %d characters", ErrInvalidInput, MaxContentRunes)
		}
		nextContent = c
	}

	nextVis := curVis
	if in.Visibility != nil {
		v := strings.ToLower(strings.TrimSpace(*in.Visibility))
		if v != "public" && v != "followers" {
			return nil, fmt.Errorf("%w: visibility must be public or followers", ErrInvalidInput)
		}
		nextVis = v
	}

	// Read media alt texts inside the same transaction to keep search_text accurate and avoid pool deadlock.
	rows, err := tx.Query(ctx, `SELECT alt_text FROM post_media WHERE post_id = $1 ORDER BY display_order ASC`, postID)
	if err != nil {
		return nil, err
	}
	var mediaInputs []MediaInput
	for rows.Next() {
		var alt string
		if scanErr := rows.Scan(&alt); scanErr != nil {
			rows.Close()
			return nil, scanErr
		}
		mediaInputs = append(mediaInputs, MediaInput{AltText: alt})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if nextContent == "" && len(mediaInputs) == 0 && quoteID == nil && len(extRaw) == 0 {
		return nil, fmt.Errorf("%w: content cannot be empty on a text-only post", ErrInvalidInput)
	}

	searchText := buildPostSearchText(nextContent, mediaInputs, decodeExternalRef(extRaw))
	if _, err := tx.Exec(ctx, `
		UPDATE posts
		SET content = $2, search_text = $3, visibility = $4, updated_at = NOW()
		WHERE post_id = $1
	`, postID, nextContent, searchText, nextVis); err != nil {
		return nil, err
	}

	if err := s.syncPostHashtagsTx(ctx, tx, postID, nextContent); err != nil {
		return nil, err
	}
	if _, err := s.syncPostMentionsTx(ctx, tx, authorID, postID, nextContent); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.Get(ctx, &authorID, postID)
}

func (s *Service) Delete(ctx context.Context, authorID, postID uuid.UUID) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var (
		ownerID   uuid.UUID
		replyTo   *uuid.UUID
		rootPost  *uuid.UUID
		rootReply *uuid.UUID
		quoteTo   *uuid.UUID
	)
	err = tx.QueryRow(ctx, `
		SELECT author_id, reply_to_post_id, root_post_id, root_reply_id, quote_post_id
		FROM posts
		WHERE post_id = $1 AND deleted_at IS NULL
		FOR UPDATE
	`, postID).Scan(&ownerID, &replyTo, &rootPost, &rootReply, &quoteTo)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if ownerID != authorID {
		return ErrForbidden
	}

	if _, err := tx.Exec(ctx, `
		UPDATE posts
		SET deleted_at = NOW(), search_text = '', updated_at = NOW()
		WHERE post_id = $1 AND deleted_at IS NULL
	`, postID); err != nil {
		return err
	}

	if err := clearPostHashtagsTx(ctx, tx, postID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM post_mentions WHERE post_id = $1`, postID); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE users
		SET post_count = GREATEST(post_count - 1, 0), updated_at = NOW()
		WHERE user_id = $1
	`, authorID); err != nil {
		return err
	}

	if replyTo != nil {
		if err := adjustReplyCountsTx(ctx, tx, replyTo, rootPost, rootReply, -1); err != nil {
			return err
		}
	}
	if quoteTo != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE posts
			SET repost_count = GREATEST(repost_count - 1, 0), updated_at = NOW()
			WHERE post_id = $1
		`, *quoteTo); err != nil {
			return err
		}
	}

	if s.pub != nil {
		if err := s.pub.Enqueue(ctx, tx, events.SubjectPostDeleted, map[string]any{
			"post_id":   postID,
			"author_id": authorID,
		}); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if s.pub != nil {
		s.pub.Notify()
	}
	return nil
}

func adjustReplyCountsTx(ctx context.Context, tx pgx.Tx, replyTo, rootPost, rootReply *uuid.UUID, delta int64) error {
	if replyTo == nil || *replyTo == uuid.Nil {
		return nil
	}
	idSet := make(map[uuid.UUID]struct{}, 2)
	if rootReply != nil && *rootReply != uuid.Nil {
		idSet[*rootReply] = struct{}{}
	}
	if rootPost != nil && *rootPost != uuid.Nil {
		idSet[*rootPost] = struct{}{}
	}
	if len(idSet) == 0 {
		idSet[*replyTo] = struct{}{}
	}
	ids := make([]uuid.UUID, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	_, err := tx.Exec(ctx, `
		UPDATE posts
		SET reply_count = GREATEST(reply_count + $2, 0), updated_at = NOW()
		WHERE post_id IN (
			SELECT post_id FROM posts WHERE post_id = ANY($1) ORDER BY post_id FOR UPDATE
		)
	`, ids, delta)
	return err
}

// Like records an idempotent like and increments like_count atomically.
func (s *Service) Like(ctx context.Context, userID, postID uuid.UUID) (int64, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	if err := s.ensurePostInteractableTx(ctx, tx, userID, postID); err != nil {
		return 0, err
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO post_likes (user_id, post_id)
		VALUES ($1, $2)
		ON CONFLICT (user_id, post_id) DO NOTHING
	`, userID, postID)
	if err != nil {
		return 0, err
	}

	var likeCount int64
	created := tag.RowsAffected() > 0
	if created {
		err = tx.QueryRow(ctx, `
			UPDATE posts SET like_count = like_count + 1
			WHERE post_id = $1
			RETURNING like_count
		`, postID).Scan(&likeCount)
	} else {
		err = tx.QueryRow(ctx, `SELECT like_count FROM posts WHERE post_id = $1`, postID).Scan(&likeCount)
	}
	if err != nil {
		return 0, err
	}

	var pending []events.NotificationDispatch
	if created {
		pending, err = s.enqueueLikeEventsTx(ctx, tx, userID, postID)
		if err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	s.flushNotifications(pending)
	return likeCount, nil
}

// Unlike removes an existing like idempotently and decrements like_count atomically.
func (s *Service) Unlike(ctx context.Context, userID, postID uuid.UUID) (int64, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM posts WHERE post_id = $1 AND deleted_at IS NULL)`, postID).Scan(&exists); err != nil {
		return 0, err
	}
	if !exists {
		return 0, ErrNotFound
	}

	tag, err := tx.Exec(ctx, `
		DELETE FROM post_likes
		WHERE user_id = $1 AND post_id = $2
	`, userID, postID)
	if err != nil {
		return 0, err
	}

	var likeCount int64
	if tag.RowsAffected() > 0 {
		err = tx.QueryRow(ctx, `
			UPDATE posts SET like_count = GREATEST(like_count - 1, 0)
			WHERE post_id = $1
			RETURNING like_count
		`, postID).Scan(&likeCount)
	} else {
		err = tx.QueryRow(ctx, `SELECT like_count FROM posts WHERE post_id = $1`, postID).Scan(&likeCount)
	}
	if err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return likeCount, nil
}

// ListReplies returns ascending chronological replies for postID.
func (s *Service) ListReplies(ctx context.Context, viewerID *uuid.UUID, postID uuid.UUID, limit int, rawCursor string) (*PageResult, error) {
	target, err := s.Get(ctx, viewerID, postID)
	if err != nil {
		return nil, err
	}
	limit = clampLimit(limit)
	cur, err := DecodeCursor(rawCursor)
	if err != nil {
		return nil, err
	}

	var viewerUUID uuid.UUID
	if viewerID != nil {
		viewerUUID = *viewerID
	}

	// A first-level comment returns all flattened nested/deeper replies; a top-level post returns its direct first-level comments
	whereParent := "p.reply_to_post_id = $1"
	if target.ReplyToPostID != nil && target.RootReplyID == nil {
		whereParent = "p.root_reply_id = $1"
	}

	args := []any{postID, viewerUUID}
	var sb strings.Builder
	sb.WriteString(`
		SELECT p.post_id, p.author_id, p.content, p.visibility, p.reply_to_post_id, p.quote_post_id, p.external_ref,
		       p.reply_count, p.like_count, p.repost_count, p.created_at, p.updated_at
		FROM posts p
		JOIN users u ON u.user_id = p.author_id
		WHERE `)
	sb.WriteString(whereParent)
	sb.WriteString(`
		  AND p.deleted_at IS NULL
		  AND u.status = 'active'
		  AND (
		      p.visibility = 'public'
		      OR p.author_id = $2
		      OR (
		          $2 <> '00000000-0000-0000-0000-000000000000'::uuid
		          AND p.visibility = 'followers'
		          AND EXISTS(SELECT 1 FROM follows f WHERE f.follower_id = $2 AND f.following_id = p.author_id)
		      )
		  )
		  AND (
		      $2 = '00000000-0000-0000-0000-000000000000'::uuid
		      OR NOT EXISTS(
		          SELECT 1 FROM user_blocks b
		          WHERE (b.blocker_id = $2 AND b.blocked_id = p.author_id)
		             OR (b.blocker_id = p.author_id AND b.blocked_id = $2)
		      )
		  )
	`)
	if cur != nil {
		args = append(args, cur.CreatedAt, cur.PostID)
		sb.WriteString(` AND (p.created_at, p.post_id) > ($3, $4)`)
	}
	args = append(args, limit+1)
	if cur != nil {
		sb.WriteString(` ORDER BY p.created_at ASC, p.post_id ASC LIMIT $5`)
	} else {
		sb.WriteString(` ORDER BY p.created_at ASC, p.post_id ASC LIMIT $3`)
	}

	return s.scanAndPaginate(ctx, viewerID, sb.String(), args, limit)
}

// ListByAuthor returns top-level posts authored by targetAuthorID visible to viewerID.
func (s *Service) ListByAuthor(ctx context.Context, viewerID *uuid.UUID, targetAuthorID uuid.UUID, limit int, rawCursor string) (*PageResult, error) {
	limit = clampLimit(limit)
	cur, err := DecodeCursor(rawCursor)
	if err != nil {
		return nil, err
	}

	var viewerUUID uuid.UUID
	if viewerID != nil {
		viewerUUID = *viewerID
	}

	args := []any{targetAuthorID, viewerUUID}
	var sb strings.Builder
	sb.WriteString(`
		SELECT p.post_id, p.author_id, p.content, p.visibility, p.reply_to_post_id, p.quote_post_id, p.external_ref,
		       p.reply_count, p.like_count, p.repost_count, p.created_at, p.updated_at
		FROM posts p
		JOIN users u ON u.user_id = p.author_id
		WHERE p.author_id = $1
		  AND p.deleted_at IS NULL
		  AND p.reply_to_post_id IS NULL
		  AND u.status = 'active'
		  AND (
		      p.visibility = 'public'
		      OR p.author_id = $2
		      OR (
		          $2 <> '00000000-0000-0000-0000-000000000000'::uuid
		          AND p.visibility = 'followers'
		          AND EXISTS(SELECT 1 FROM follows f WHERE f.follower_id = $2 AND f.following_id = p.author_id)
		      )
		  )
		  AND (
		      $2 = '00000000-0000-0000-0000-000000000000'::uuid
		      OR NOT EXISTS(
		          SELECT 1 FROM user_blocks b
		          WHERE (b.blocker_id = $2 AND b.blocked_id = p.author_id)
		             OR (b.blocker_id = p.author_id AND b.blocked_id = $2)
		      )
		  )
	`)
	if cur != nil {
		args = append(args, cur.CreatedAt, cur.PostID)
		sb.WriteString(` AND (p.created_at, p.post_id) < ($3, $4)`)
	}
	args = append(args, limit+1)
	if cur != nil {
		sb.WriteString(` ORDER BY p.created_at DESC, p.post_id DESC LIMIT $5`)
	} else {
		sb.WriteString(` ORDER BY p.created_at DESC, p.post_id DESC LIMIT $3`)
	}

	return s.scanAndPaginate(ctx, viewerID, sb.String(), args, limit)
}

// FollowingFeed returns top-level posts from followed accounts plus the user's own posts, newest first.
func (s *Service) FollowingFeed(ctx context.Context, viewerID uuid.UUID, limit int, rawCursor string) (*PageResult, error) {
	limit = clampLimit(limit)
	cur, err := DecodeCursor(rawCursor)
	if err != nil {
		return nil, err
	}

	args := []any{viewerID}
	var sb strings.Builder
	sb.WriteString(`
		SELECT p.post_id, p.author_id, p.content, p.visibility, p.reply_to_post_id, p.quote_post_id, p.external_ref,
		       p.reply_count, p.like_count, p.repost_count, p.created_at, p.updated_at
		FROM posts p
		JOIN users u ON u.user_id = p.author_id
		WHERE p.deleted_at IS NULL
		  AND p.reply_to_post_id IS NULL
		  AND u.status = 'active'
		  AND (
		      p.author_id = $1
		      OR EXISTS(SELECT 1 FROM follows f WHERE f.follower_id = $1 AND f.following_id = p.author_id)
		  )
		  AND NOT EXISTS(
		      SELECT 1 FROM user_blocks b
		      WHERE (b.blocker_id = $1 AND b.blocked_id = p.author_id)
		         OR (b.blocker_id = p.author_id AND b.blocked_id = $1)
		  )
		  AND NOT EXISTS(
		      SELECT 1 FROM user_mutes m
		      WHERE m.muter_id = $1 AND m.muted_id = p.author_id
		  )
	`)
	if cur != nil {
		args = append(args, cur.CreatedAt, cur.PostID)
		sb.WriteString(` AND (p.created_at, p.post_id) < ($2, $3)`)
	}
	args = append(args, limit+1)
	if cur != nil {
		sb.WriteString(` ORDER BY p.created_at DESC, p.post_id DESC LIMIT $4`)
	} else {
		sb.WriteString(` ORDER BY p.created_at DESC, p.post_id DESC LIMIT $2`)
	}

	return s.scanAndPaginate(ctx, &viewerID, sb.String(), args, limit)
}

// ExploreFeed returns recent public top-level posts excluding blocked/muted users.
func (s *Service) ExploreFeed(ctx context.Context, viewerID *uuid.UUID, limit int, rawCursor string) (*PageResult, error) {
	limit = clampLimit(limit)
	cur, err := DecodeCursor(rawCursor)
	if err != nil {
		return nil, err
	}

	var viewerUUID uuid.UUID
	if viewerID != nil {
		viewerUUID = *viewerID
	}

	args := []any{viewerUUID}
	var sb strings.Builder
	sb.WriteString(`
		SELECT p.post_id, p.author_id, p.content, p.visibility, p.reply_to_post_id, p.quote_post_id, p.external_ref,
		       p.reply_count, p.like_count, p.repost_count, p.created_at, p.updated_at
		FROM posts p
		JOIN users u ON u.user_id = p.author_id
		WHERE p.deleted_at IS NULL
		  AND p.visibility = 'public'
		  AND p.reply_to_post_id IS NULL
		  AND u.status = 'active'
		  AND (
		      $1 = '00000000-0000-0000-0000-000000000000'::uuid
		      OR (
		          NOT EXISTS(
		              SELECT 1 FROM user_blocks b
		              WHERE (b.blocker_id = $1 AND b.blocked_id = p.author_id)
		                 OR (b.blocker_id = p.author_id AND b.blocked_id = $1)
		          )
		          AND NOT EXISTS(
		              SELECT 1 FROM user_mutes m
		              WHERE m.muter_id = $1 AND m.muted_id = p.author_id
		          )
		      )
		  )
	`)
	if cur != nil {
		args = append(args, cur.CreatedAt, cur.PostID)
		sb.WriteString(` AND (p.created_at, p.post_id) < ($2, $3)`)
	}
	args = append(args, limit+1)
	if cur != nil {
		sb.WriteString(` ORDER BY p.created_at DESC, p.post_id DESC LIMIT $4`)
	} else {
		sb.WriteString(` ORDER BY p.created_at DESC, p.post_id DESC LIMIT $2`)
	}

	return s.scanAndPaginate(ctx, viewerID, sb.String(), args, limit)
}

func (s *Service) scanAndPaginate(ctx context.Context, viewerID *uuid.UUID, query string, args []any, limit int) (*PageResult, error) {
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	posts := make([]Post, 0, limit+1)
	for rows.Next() {
		var p Post
		if err := scanPostBase(rows, &p); err != nil {
			return nil, err
		}
		posts = append(posts, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	hasMore := len(posts) > limit
	var nextCursor string
	if hasMore {
		posts = posts[:limit]
		last := posts[len(posts)-1]
		nextCursor = EncodeCursor(last.CreatedAt, last.PostID)
	}

	if err := s.hydratePosts(ctx, viewerID, posts); err != nil {
		return nil, err
	}

	return &PageResult{
		Items:      posts,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

// hydratePosts batch-loads authors, media attachments, and viewer like/repost flags without N+1 queries.
func (s *Service) hydratePosts(ctx context.Context, viewerID *uuid.UUID, posts []Post) error {
	if len(posts) == 0 {
		return nil
	}

	postIDs := make([]uuid.UUID, len(posts))
	authorSet := make(map[uuid.UUID]struct{}, len(posts))
	authorIDs := make([]uuid.UUID, 0, len(posts))
	for i := range posts {
		posts[i].Media = []MediaItem{}
		postIDs[i] = posts[i].PostID
		if _, ok := authorSet[posts[i].AuthorID]; !ok {
			authorSet[posts[i].AuthorID] = struct{}{}
			authorIDs = append(authorIDs, posts[i].AuthorID)
		}
	}

	// 1. Authors
	authors := make(map[uuid.UUID]AuthorSummary, len(authorIDs))
	aRows, err := s.db.Query(ctx, `
		SELECT user_id, username, display_name, avatar_file_id
		FROM users
		WHERE user_id = ANY($1)
	`, authorIDs)
	if err != nil {
		return err
	}
	for aRows.Next() {
		var a AuthorSummary
		if err := aRows.Scan(&a.UserID, &a.Username, &a.DisplayName, &a.AvatarFileID); err != nil {
			aRows.Close()
			return err
		}
		if s.storage != nil && a.AvatarFileID != nil {
			a.AvatarURL = s.storage.BuildImageURL(*a.AvatarFileID, "thumbnail", viewerID, false)
		}
		authors[a.UserID] = a
	}
	aRows.Close()
	if err := aRows.Err(); err != nil {
		return err
	}

	// 2. Media
	mediaByPost := make(map[uuid.UUID][]MediaItem, len(postIDs))
	mRows, err := s.db.Query(ctx, `
		SELECT id, post_id, file_id, display_order, alt_text, metadata
		FROM post_media
		WHERE post_id = ANY($1)
		ORDER BY post_id, display_order ASC
	`, postIDs)
	if err != nil {
		return err
	}
	for mRows.Next() {
		var (
			postID uuid.UUID
			m      MediaItem
			meta   []byte
		)
		if err := mRows.Scan(&m.ID, &postID, &m.FileID, &m.DisplayOrder, &m.AltText, &meta); err != nil {
			mRows.Close()
			return err
		}
		if len(meta) > 0 && string(meta) != "{}" {
			m.Metadata = json.RawMessage(meta)
		}
		mediaByPost[postID] = append(mediaByPost[postID], m)
	}
	mRows.Close()
	if err := mRows.Err(); err != nil {
		return err
	}

	// 3. Viewer like/repost state
	likedSet := make(map[uuid.UUID]bool)
	repostedSet := make(map[uuid.UUID]bool)
	bookmarkedSet := make(map[uuid.UUID]bool)
	if viewerID != nil && *viewerID != uuid.Nil {
		lRows, err := s.db.Query(ctx, `
			SELECT post_id FROM post_likes
			WHERE user_id = $1 AND post_id = ANY($2)
		`, *viewerID, postIDs)
		if err != nil {
			return err
		}
		for lRows.Next() {
			var pid uuid.UUID
			if err := lRows.Scan(&pid); err != nil {
				lRows.Close()
				return err
			}
			likedSet[pid] = true
		}
		lRows.Close()
		if err := lRows.Err(); err != nil {
			return err
		}

		rRows, err := s.db.Query(ctx, `
			SELECT post_id FROM post_reposts
			WHERE user_id = $1 AND post_id = ANY($2)
		`, *viewerID, postIDs)
		if err != nil {
			return err
		}
		for rRows.Next() {
			var pid uuid.UUID
			if err := rRows.Scan(&pid); err != nil {
				rRows.Close()
				return err
			}
			repostedSet[pid] = true
		}
		rRows.Close()
		if err := rRows.Err(); err != nil {
			return err
		}

		bRows, err := s.db.Query(ctx, `
			SELECT post_id FROM post_bookmarks
			WHERE user_id = $1 AND post_id = ANY($2)
		`, *viewerID, postIDs)
		if err != nil {
			return err
		}
		for bRows.Next() {
			var pid uuid.UUID
			if err := bRows.Scan(&pid); err != nil {
				bRows.Close()
				return err
			}
			bookmarkedSet[pid] = true
		}
		bRows.Close()
		if err := bRows.Err(); err != nil {
			return err
		}
	}

	for i := range posts {
		if a, ok := authors[posts[i].AuthorID]; ok {
			posts[i].Author = a
		}
		needsGrant := posts[i].Visibility == "followers"
		if items, ok := mediaByPost[posts[i].PostID]; ok {
			for j := range items {
				if isUnavailableMediaMeta(items[j].Metadata) {
					items[j].Unavailable = true
					continue
				}
				if s.storage != nil {
					itemPrivate := needsGrant || isPrivateMediaMeta(items[j].Metadata)
					items[j].URL = s.storage.BuildImageURL(items[j].FileID, "medium", viewerID, itemPrivate)
					items[j].ThumbnailURL = s.storage.BuildImageURL(items[j].FileID, "thumbnail", viewerID, itemPrivate)
				}
			}
			posts[i].Media = items
		}
		posts[i].IsLiked = likedSet[posts[i].PostID]
		posts[i].IsReposted = repostedSet[posts[i].PostID]
		posts[i].IsBookmarked = bookmarkedSet[posts[i].PostID]
	}
	if err := s.hydrateQuotePosts(ctx, viewerID, posts); err != nil {
		return err
	}
	if err := s.hydrateReplyMeta(ctx, viewerID, posts); err != nil {
		return err
	}
	return nil
}

func (s *Service) hydrateReplyMeta(ctx context.Context, viewerID *uuid.UUID, posts []Post) error {
	replyIDs := make([]uuid.UUID, 0)
	for i := range posts {
		if posts[i].ReplyToPostID != nil && *posts[i].ReplyToPostID != uuid.Nil {
			replyIDs = append(replyIDs, posts[i].PostID)
		}
	}
	if len(replyIDs) == 0 {
		return nil
	}

	type replyMeta struct {
		rootPostID    *uuid.UUID
		rootReplyID   *uuid.UUID
		replyToAuthor AuthorSummary
	}
	byID := make(map[uuid.UUID]replyMeta, len(replyIDs))

	rows, err := s.db.Query(ctx, `
		SELECT p.post_id, p.root_post_id, p.root_reply_id,
		       pu.user_id, pu.username, pu.display_name, pu.avatar_file_id
		FROM posts p
		JOIN posts parent ON parent.post_id = p.reply_to_post_id
		JOIN users pu ON pu.user_id = parent.author_id
		WHERE p.post_id = ANY($1)
	`, replyIDs)
	if err != nil {
		return err
	}
	for rows.Next() {
		var (
			pid uuid.UUID
			m   replyMeta
		)
		if scanErr := rows.Scan(
			&pid, &m.rootPostID, &m.rootReplyID,
			&m.replyToAuthor.UserID, &m.replyToAuthor.Username, &m.replyToAuthor.DisplayName, &m.replyToAuthor.AvatarFileID,
		); scanErr != nil {
			rows.Close()
			return scanErr
		}
		if s.storage != nil && m.replyToAuthor.AvatarFileID != nil {
			m.replyToAuthor.AvatarURL = s.storage.BuildImageURL(*m.replyToAuthor.AvatarFileID, "thumbnail", viewerID, false)
		}
		byID[pid] = m
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for i := range posts {
		if m, ok := byID[posts[i].PostID]; ok {
			posts[i].RootPostID = m.rootPostID
			posts[i].RootReplyID = m.rootReplyID
			authorCopy := m.replyToAuthor
			posts[i].ReplyToAuthor = &authorCopy
		}
	}
	return nil
}

func (s *Service) ensurePostInteractableTx(ctx context.Context, tx pgx.Tx, actorID, postID uuid.UUID) error {
	var (
		authorID   uuid.UUID
		visibility string
	)
	err := tx.QueryRow(ctx, `
		SELECT p.author_id, p.visibility
		FROM posts p
		JOIN users u ON u.user_id = p.author_id
		WHERE p.post_id = $1 AND p.deleted_at IS NULL AND u.status = 'active'
	`, postID).Scan(&authorID, &visibility)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if authorID == actorID {
		return nil
	}

	var blocked bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM user_blocks
			WHERE (blocker_id = $1 AND blocked_id = $2)
			   OR (blocker_id = $2 AND blocked_id = $1)
		)
	`, actorID, authorID).Scan(&blocked); err != nil {
		return err
	}
	if blocked {
		return ErrForbidden
	}

	if visibility == "followers" {
		var follows bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM follows WHERE follower_id = $1 AND following_id = $2)
		`, actorID, authorID).Scan(&follows); err != nil {
			return err
		}
		if !follows {
			return ErrForbidden
		}
	}
	return nil
}

func (s *Service) findExistingClientPost(ctx context.Context, authorID uuid.UUID, clientPostID string) (uuid.UUID, bool, error) {
	var id uuid.UUID
	err := s.db.QueryRow(ctx, `
		SELECT post_id FROM posts
		WHERE author_id = $1 AND client_post_id = $2
	`, authorID, clientPostID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	return id, true, nil
}

func buildPostSearchText(content string, media []MediaInput, extRef *ExternalRef) string {
	var parts []string
	if content != "" {
		parts = append(parts, content)
	}
	for _, m := range media {
		if m.AltText != "" {
			parts = append(parts, m.AltText)
		}
	}
	if extRef != nil {
		if extRef.Title != "" {
			parts = append(parts, extRef.Title)
		}
		if extRef.Excerpt != "" {
			parts = append(parts, extRef.Excerpt)
		}
	}
	return NormalizeSearchText(strings.Join(parts, " "))
}

func isUnavailableMediaMeta(meta json.RawMessage) bool {
	if len(meta) == 0 {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal(meta, &m); err != nil {
		return false
	}
	v, _ := m["unavailable"].(bool)
	return v
}

func isPrivateMediaMeta(meta json.RawMessage) bool {
	if len(meta) == 0 {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal(meta, &m); err != nil {
		return false
	}
	v, _ := m["visibility"].(string)
	return strings.EqualFold(v, "private")
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return DefaultPageLimit
	}
	if limit > MaxPageLimit {
		return MaxPageLimit
	}
	return limit
}

// Repost records an idempotent plain repost and increments repost_count atomically.
func (s *Service) Repost(ctx context.Context, userID, postID uuid.UUID) (int64, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	if err := s.ensurePostInteractableTx(ctx, tx, userID, postID); err != nil {
		return 0, err
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO post_reposts (user_id, post_id)
		VALUES ($1, $2)
		ON CONFLICT (user_id, post_id) DO NOTHING
	`, userID, postID)
	if err != nil {
		return 0, err
	}

	var repostCount int64
	created := tag.RowsAffected() > 0
	if created {
		err = tx.QueryRow(ctx, `
			UPDATE posts SET repost_count = repost_count + 1
			WHERE post_id = $1
			RETURNING repost_count
		`, postID).Scan(&repostCount)
	} else {
		err = tx.QueryRow(ctx, `SELECT repost_count FROM posts WHERE post_id = $1`, postID).Scan(&repostCount)
	}
	if err != nil {
		return 0, err
	}

	var pending []events.NotificationDispatch
	if created {
		pending, err = s.enqueueRepostEventsTx(ctx, tx, userID, postID)
		if err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	s.flushNotifications(pending)
	return repostCount, nil
}

// Unrepost removes an existing plain repost idempotently and decrements repost_count.
func (s *Service) Unrepost(ctx context.Context, userID, postID uuid.UUID) (int64, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM posts WHERE post_id = $1 AND deleted_at IS NULL)`, postID).Scan(&exists); err != nil {
		return 0, err
	}
	if !exists {
		return 0, ErrNotFound
	}

	tag, err := tx.Exec(ctx, `
		DELETE FROM post_reposts
		WHERE user_id = $1 AND post_id = $2
	`, userID, postID)
	if err != nil {
		return 0, err
	}

	var repostCount int64
	if tag.RowsAffected() > 0 {
		err = tx.QueryRow(ctx, `
			UPDATE posts SET repost_count = GREATEST(repost_count - 1, 0)
			WHERE post_id = $1
			RETURNING repost_count
		`, postID).Scan(&repostCount)
	} else {
		err = tx.QueryRow(ctx, `SELECT repost_count FROM posts WHERE post_id = $1`, postID).Scan(&repostCount)
	}
	if err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return repostCount, nil
}

// hydrateQuotePosts batch-loads 1-level quoted posts respecting visibility and blocks;
// deleted, blocked, or unauthorized originals are surfaced as QuoteUnavailable = true.
func (s *Service) hydrateQuotePosts(ctx context.Context, viewerID *uuid.UUID, posts []Post) error {
	quoteSet := make(map[uuid.UUID]struct{})
	quoteIDs := make([]uuid.UUID, 0)
	for i := range posts {
		if posts[i].QuotePostID != nil && *posts[i].QuotePostID != uuid.Nil {
			qid := *posts[i].QuotePostID
			if _, ok := quoteSet[qid]; !ok {
				quoteSet[qid] = struct{}{}
				quoteIDs = append(quoteIDs, qid)
			}
		}
	}
	if len(quoteIDs) == 0 {
		return nil
	}

	var viewerUUID uuid.UUID
	if viewerID != nil {
		viewerUUID = *viewerID
	}

	rows, err := s.db.Query(ctx, `
		SELECT p.post_id, p.author_id, p.content, p.visibility, p.created_at,
		       u.username, u.display_name, u.avatar_file_id
		FROM posts p
		JOIN users u ON u.user_id = p.author_id
		WHERE p.post_id = ANY($1)
		  AND p.deleted_at IS NULL
		  AND u.status = 'active'
		  AND (
		      p.visibility = 'public'
		      OR p.author_id = $2
		      OR (
		          $2 <> '00000000-0000-0000-0000-000000000000'::uuid
		          AND p.visibility = 'followers'
		          AND EXISTS(SELECT 1 FROM follows f WHERE f.follower_id = $2 AND f.following_id = p.author_id)
		      )
		  )
		  AND (
		      $2 = '00000000-0000-0000-0000-000000000000'::uuid
		      OR NOT EXISTS(
		          SELECT 1 FROM user_blocks b
		          WHERE (b.blocker_id = $2 AND b.blocked_id = p.author_id)
		             OR (b.blocker_id = p.author_id AND b.blocked_id = $2)
		      )
		  )
	`, quoteIDs, viewerUUID)
	if err != nil {
		return err
	}

	byID := make(map[uuid.UUID]*QuotedPost, len(quoteIDs))
	visibleIDs := make([]uuid.UUID, 0, len(quoteIDs))
	for rows.Next() {
		qp := &QuotedPost{Media: []MediaItem{}}
		if scanErr := rows.Scan(
			&qp.PostID, &qp.AuthorID, &qp.Content, &qp.Visibility, &qp.CreatedAt,
			&qp.Author.Username, &qp.Author.DisplayName, &qp.Author.AvatarFileID,
		); scanErr != nil {
			rows.Close()
			return scanErr
		}
		qp.Author.UserID = qp.AuthorID
		if s.storage != nil && qp.Author.AvatarFileID != nil {
			qp.Author.AvatarURL = s.storage.BuildImageURL(*qp.Author.AvatarFileID, "thumbnail", viewerID, false)
		}
		byID[qp.PostID] = qp
		visibleIDs = append(visibleIDs, qp.PostID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	if len(visibleIDs) > 0 {
		mRows, err := s.db.Query(ctx, `
			SELECT id, post_id, file_id, display_order, alt_text, metadata
			FROM post_media
			WHERE post_id = ANY($1)
			ORDER BY post_id, display_order ASC
		`, visibleIDs)
		if err != nil {
			return err
		}
		for mRows.Next() {
			var (
				pid  uuid.UUID
				m    MediaItem
				meta []byte
			)
			if scanErr := mRows.Scan(&m.ID, &pid, &m.FileID, &m.DisplayOrder, &m.AltText, &meta); scanErr != nil {
				mRows.Close()
				return scanErr
			}
			if len(meta) > 0 && string(meta) != "{}" {
				m.Metadata = json.RawMessage(meta)
			}
			if qp, ok := byID[pid]; ok {
				if isUnavailableMediaMeta(m.Metadata) {
					m.Unavailable = true
				} else if s.storage != nil {
					needsGrant := qp.Visibility == "followers" || isPrivateMediaMeta(m.Metadata)
					m.URL = s.storage.BuildImageURL(m.FileID, "medium", viewerID, needsGrant)
					m.ThumbnailURL = s.storage.BuildImageURL(m.FileID, "thumbnail", viewerID, needsGrant)
				}
				qp.Media = append(qp.Media, m)
			}
		}
		mRows.Close()
		if err := mRows.Err(); err != nil {
			return err
		}
	}

	for i := range posts {
		if posts[i].QuotePostID == nil || *posts[i].QuotePostID == uuid.Nil {
			continue
		}
		if qp, ok := byID[*posts[i].QuotePostID]; ok {
			posts[i].QuotePost = qp
			posts[i].QuoteUnavailable = false
		} else {
			posts[i].QuotePost = nil
			posts[i].QuoteUnavailable = true
		}
	}
	return nil
}

func (s *Service) syncPostHashtagsTx(ctx context.Context, tx pgx.Tx, postID uuid.UUID, content string) error {
	extracted := ExtractHashtags(content)

	// Load existing tag IDs bound to this post.
	oldRows, err := tx.Query(ctx, `SELECT hashtag_id FROM post_hashtags WHERE post_id = $1`, postID)
	if err != nil {
		return err
	}
	oldSet := make(map[uuid.UUID]struct{})
	for oldRows.Next() {
		var id uuid.UUID
		if scanErr := oldRows.Scan(&id); scanErr != nil {
			oldRows.Close()
			return scanErr
		}
		oldSet[id] = struct{}{}
	}
	oldRows.Close()
	if err := oldRows.Err(); err != nil {
		return err
	}

	newSet := make(map[uuid.UUID]struct{}, len(extracted))
	for _, tag := range extracted {
		var tagID uuid.UUID
		err := tx.QueryRow(ctx, `
			INSERT INTO hashtags (hashtag_id, name, normalized_name)
			VALUES ($1, $2, $3)
			ON CONFLICT (normalized_name)
			DO UPDATE SET normalized_name = EXCLUDED.normalized_name
			RETURNING hashtag_id
		`, uuid.New(), tag.Display, tag.Normalized).Scan(&tagID)
		if err != nil {
			return err
		}
		newSet[tagID] = struct{}{}
	}

	var toRemove, toAdd []uuid.UUID
	for id := range oldSet {
		if _, keep := newSet[id]; !keep {
			toRemove = append(toRemove, id)
		}
	}
	for id := range newSet {
		if _, had := oldSet[id]; !had {
			toAdd = append(toAdd, id)
		}
	}

	if len(toRemove) > 0 {
		if _, err := tx.Exec(ctx, `
			DELETE FROM post_hashtags
			WHERE post_id = $1 AND hashtag_id = ANY($2)
		`, postID, toRemove); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE hashtags
			SET post_count = GREATEST(post_count - 1, 0)
			WHERE hashtag_id IN (
				SELECT hashtag_id FROM hashtags WHERE hashtag_id = ANY($1) ORDER BY hashtag_id FOR UPDATE
			)
		`, toRemove); err != nil {
			return err
		}
	}

	if len(toAdd) > 0 {
		for _, id := range toAdd {
			if _, err := tx.Exec(ctx, `
				INSERT INTO post_hashtags (post_id, hashtag_id)
				VALUES ($1, $2)
				ON CONFLICT DO NOTHING
			`, postID, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE hashtags
			SET post_count = post_count + 1
			WHERE hashtag_id IN (
				SELECT hashtag_id FROM hashtags WHERE hashtag_id = ANY($1) ORDER BY hashtag_id FOR UPDATE
			)
		`, toAdd); err != nil {
			return err
		}
	}
	return nil
}

func clearPostHashtagsTx(ctx context.Context, tx pgx.Tx, postID uuid.UUID) error {
	rows, err := tx.Query(ctx, `
		DELETE FROM post_hashtags
		WHERE post_id = $1
		RETURNING hashtag_id
	`, postID)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if scanErr := rows.Scan(&id); scanErr != nil {
			rows.Close()
			return scanErr
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE hashtags
		SET post_count = GREATEST(post_count - 1, 0)
		WHERE hashtag_id IN (
			SELECT hashtag_id FROM hashtags WHERE hashtag_id = ANY($1) ORDER BY hashtag_id FOR UPDATE
		)
	`, ids)
	return err
}

func (s *Service) syncPostMentionsTx(ctx context.Context, tx pgx.Tx, authorID, postID uuid.UUID, content string) ([]uuid.UUID, error) {
	if _, err := tx.Exec(ctx, `DELETE FROM post_mentions WHERE post_id = $1`, postID); err != nil {
		return nil, err
	}
	usernames := ExtractMentions(content)
	if len(usernames) == 0 {
		return nil, nil
	}

	rows, err := tx.Query(ctx, `
		SELECT u.user_id
		FROM users u
		WHERE u.normalized_username = ANY($1)
		  AND u.status = 'active'
		  AND u.user_id <> $2
		  AND NOT EXISTS(
		      SELECT 1 FROM user_blocks b
		      WHERE (b.blocker_id = $2 AND b.blocked_id = u.user_id)
		         OR (b.blocker_id = u.user_id AND b.blocked_id = $2)
		  )
	`, usernames, authorID)
	if err != nil {
		return nil, err
	}
	var mentionedIDs []uuid.UUID
	for rows.Next() {
		var uid uuid.UUID
		if scanErr := rows.Scan(&uid); scanErr != nil {
			rows.Close()
			return nil, scanErr
		}
		mentionedIDs = append(mentionedIDs, uid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, uid := range mentionedIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO post_mentions (post_id, mentioned_user_id)
			VALUES ($1, $2)
			ON CONFLICT DO NOTHING
		`, postID, uid); err != nil {
			return nil, err
		}
	}
	return mentionedIDs, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPostBase(row rowScanner, p *Post) error {
	var extRaw []byte
	if err := row.Scan(
		&p.PostID, &p.AuthorID, &p.Content, &p.Visibility, &p.ReplyToPostID, &p.QuotePostID, &extRaw,
		&p.ReplyCount, &p.LikeCount, &p.RepostCount, &p.CreatedAt, &p.UpdatedAt,
	); err != nil {
		return err
	}
	p.ExternalRef = decodeExternalRef(extRaw)
	return nil
}

func decodeExternalRef(raw []byte) *ExternalRef {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var ref ExternalRef
	if err := json.Unmarshal(raw, &ref); err != nil {
		return nil
	}
	if strings.TrimSpace(ref.SourceApp) == "" || strings.TrimSpace(ref.SourceURL) == "" {
		return nil
	}
	return &ref
}

func truncateRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

func validateExternalRef(in *ExternalRef) (*ExternalRef, error) {
	if in == nil {
		return nil, nil
	}
	app := strings.ToLower(strings.TrimSpace(in.SourceApp))
	if app != "nomio" {
		return nil, fmt.Errorf("%w: unsupported source_app", ErrInvalidInput)
	}
	contentID := strings.TrimSpace(in.SourceContentID)
	if contentID == "" {
		return nil, fmt.Errorf("%w: source_content_id is required", ErrInvalidInput)
	}
	rawURL := strings.TrimSpace(in.SourceURL)
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("%w: source_url must be a valid http(s) URL", ErrInvalidInput)
	}
	return &ExternalRef{
		SourceApp:       app,
		SourceContentID: contentID,
		SourceURL:       rawURL,
		Title:           truncateRunes(in.Title, 200),
		Excerpt:         truncateRunes(in.Excerpt, 300),
	}, nil
}

func loadActorNameTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID) string {
	var name string
	_ = tx.QueryRow(ctx, `
		SELECT COALESCE(NULLIF(BTRIM(display_name), ''), username)
		FROM users WHERE user_id = $1
	`, userID).Scan(&name)
	return strings.TrimSpace(name)
}

func (s *Service) queueNotificationTx(ctx context.Context, tx pgx.Tx, req events.NotificationDispatch) (*events.NotificationDispatch, error) {
	if s.pub == nil || len(req.RecipientUserIDs) == 0 {
		return nil, nil
	}
	queued, err := s.pub.EnqueueNotification(ctx, tx, req)
	if err != nil {
		return nil, err
	}
	if queued {
		return nil, nil
	}
	return &req, nil
}

func (s *Service) flushNotifications(pending []events.NotificationDispatch) {
	if s.pub == nil {
		return
	}
	s.pub.Notify()
	for _, req := range pending {
		s.pub.DispatchNotificationHTTP(req)
	}
}

func (s *Service) enqueueCreateEventsTx(
	ctx context.Context,
	tx pgx.Tx,
	authorID, postID uuid.UUID,
	vis, content string,
	in CreateInput,
	mentionedIDs []uuid.UUID,
) ([]events.NotificationDispatch, error) {
	if s.pub == nil {
		return nil, nil
	}

	if err := s.pub.Enqueue(ctx, tx, events.SubjectPostCreated, map[string]any{
		"post_id":          postID,
		"author_id":        authorID,
		"visibility":       vis,
		"reply_to_post_id": in.ReplyToPostID,
		"quote_post_id":    in.QuotePostID,
	}); err != nil {
		return nil, err
	}

	actorName := loadActorNameTx(ctx, tx, authorID)
	excerpt := events.TruncateExcerpt(content, 80)
	deepLink := "/post/" + postID.String()
	var pending []events.NotificationDispatch
	var skipMention uuid.UUID

	if in.ReplyToPostID != nil {
		var parentAuthor uuid.UUID
		if err := tx.QueryRow(ctx, `
			SELECT author_id FROM posts WHERE post_id = $1
		`, *in.ReplyToPostID).Scan(&parentAuthor); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if parentAuthor != uuid.Nil && parentAuthor != authorID {
			note, err := s.queueNotificationTx(ctx, tx, events.NotificationDispatch{
				NotificationType: "social.reply",
				RecipientUserIDs: []uuid.UUID{parentAuthor},
				ActorID:          &authorID,
				Target:           &events.NotificationTarget{Type: "post", ID: postID.String()},
				Title:            events.FormatTitle(actorName, "ᠬᠠᠷᠢᠭᠤᠯᠪᠠ"),
				Body:             excerpt,
				DeepLink:         deepLink,
				DedupKey:         "zuno:reply:" + postID.String(),
				Priority:         "high",
			})
			if err != nil {
				return nil, err
			}
			if note != nil {
				pending = append(pending, *note)
			}
			skipMention = parentAuthor
		}
	}

	if in.QuotePostID != nil {
		var quoteAuthor uuid.UUID
		if err := tx.QueryRow(ctx, `
			SELECT author_id FROM posts WHERE post_id = $1
		`, *in.QuotePostID).Scan(&quoteAuthor); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if quoteAuthor != uuid.Nil && quoteAuthor != authorID {
			note, err := s.queueNotificationTx(ctx, tx, events.NotificationDispatch{
				NotificationType: "social.repost",
				RecipientUserIDs: []uuid.UUID{quoteAuthor},
				ActorID:          &authorID,
				Target:           &events.NotificationTarget{Type: "post", ID: postID.String()},
				Title:            events.FormatTitle(actorName, "ᠡᠰᠢᠯᠡᠵᠦ ᠳᠠᠮᠵᠢᠭᠤᠯᠪᠠ"),
				Body:             excerpt,
				DeepLink:         deepLink,
				DedupKey:         "zuno:quote:" + postID.String(),
			})
			if err != nil {
				return nil, err
			}
			if note != nil {
				pending = append(pending, *note)
			}
		}
	}

	recipients := make([]uuid.UUID, 0, len(mentionedIDs))
	for _, uid := range mentionedIDs {
		if uid == authorID || uid == skipMention {
			continue
		}
		recipients = append(recipients, uid)
	}
	if len(recipients) > 0 {
		if err := s.pub.Enqueue(ctx, tx, events.SubjectSocialMentioned, map[string]any{
			"post_id":            postID,
			"author_id":          authorID,
			"mentioned_user_ids": recipients,
		}); err != nil {
			return nil, err
		}
		note, err := s.queueNotificationTx(ctx, tx, events.NotificationDispatch{
			NotificationType: "social.mention",
			RecipientUserIDs: recipients,
			ActorID:          &authorID,
			Target:           &events.NotificationTarget{Type: "post", ID: postID.String()},
			Title:            events.FormatTitle(actorName, "ᠴᠢᠮᠠᠢ ᠳᠤᠷᠠᠳᠪᠠ"),
			Body:             excerpt,
			DeepLink:         deepLink,
			DedupKey:         "zuno:mention:" + postID.String(),
			Priority:         "high",
		})
		if err != nil {
			return nil, err
		}
		if note != nil {
			pending = append(pending, *note)
		}
	}

	return pending, nil
}

func (s *Service) enqueueLikeEventsTx(ctx context.Context, tx pgx.Tx, userID, postID uuid.UUID) ([]events.NotificationDispatch, error) {
	if s.pub == nil {
		return nil, nil
	}
	var postAuthor uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT author_id FROM posts WHERE post_id = $1`, postID).Scan(&postAuthor); err != nil {
		return nil, err
	}
	if postAuthor == userID {
		return nil, nil
	}
	if err := s.pub.Enqueue(ctx, tx, events.SubjectSocialLiked, map[string]any{
		"post_id":   postID,
		"user_id":   userID,
		"author_id": postAuthor,
	}); err != nil {
		return nil, err
	}
	note, err := s.queueNotificationTx(ctx, tx, events.NotificationDispatch{
		NotificationType: "social.like",
		RecipientUserIDs: []uuid.UUID{postAuthor},
		ActorID:          &userID,
		Target:           &events.NotificationTarget{Type: "post", ID: postID.String()},
		Title:            events.FormatTitle(loadActorNameTx(ctx, tx, userID), "ᠲᠠᠭᠠᠯᠠᠪᠠ"),
		DeepLink:         "/post/" + postID.String(),
		DedupKey:         fmt.Sprintf("zuno:like:%s:%s", postID, userID),
	})
	if err != nil {
		return nil, err
	}
	if note != nil {
		return []events.NotificationDispatch{*note}, nil
	}
	return nil, nil
}

func (s *Service) enqueueRepostEventsTx(ctx context.Context, tx pgx.Tx, userID, postID uuid.UUID) ([]events.NotificationDispatch, error) {
	if s.pub == nil {
		return nil, nil
	}
	var postAuthor uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT author_id FROM posts WHERE post_id = $1`, postID).Scan(&postAuthor); err != nil {
		return nil, err
	}
	if postAuthor == userID {
		return nil, nil
	}
	if err := s.pub.Enqueue(ctx, tx, events.SubjectSocialReposted, map[string]any{
		"post_id":   postID,
		"user_id":   userID,
		"author_id": postAuthor,
	}); err != nil {
		return nil, err
	}
	note, err := s.queueNotificationTx(ctx, tx, events.NotificationDispatch{
		NotificationType: "social.repost",
		RecipientUserIDs: []uuid.UUID{postAuthor},
		ActorID:          &userID,
		Target:           &events.NotificationTarget{Type: "post", ID: postID.String()},
		Title:            events.FormatTitle(loadActorNameTx(ctx, tx, userID), "ᠳᠠᠮᠵᠢᠭᠤᠯᠪᠠ"),
		DeepLink:         "/post/" + postID.String(),
		DedupKey:         fmt.Sprintf("zuno:repost:%s:%s", postID, userID),
	})
	if err != nil {
		return nil, err
	}
	if note != nil {
		return []events.NotificationDispatch{*note}, nil
	}
	return nil, nil
}
