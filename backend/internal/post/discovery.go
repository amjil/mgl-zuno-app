package post

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const searchContextTimeout = 4 * time.Second

var ErrSearchTimeout = errors.New("search timed out")

type Hashtag struct {
	HashtagID      uuid.UUID `json:"hashtag_id"`
	Name           string    `json:"name"`
	NormalizedName string    `json:"normalized_name"`
	PostCount      int64     `json:"post_count"`
	RecentCount    int64     `json:"recent_count,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

func (s *Service) GetHashtag(ctx context.Context, rawName string) (*Hashtag, error) {
	norm := NormalizeHashtag(rawName)
	if norm == "" {
		return nil, fmt.Errorf("%w: invalid hashtag", ErrInvalidInput)
	}

	var h Hashtag
	err := s.db.QueryRow(ctx, `
		SELECT hashtag_id, name, normalized_name, post_count, created_at
		FROM hashtags
		WHERE normalized_name = $1
	`, norm).Scan(&h.HashtagID, &h.Name, &h.NormalizedName, &h.PostCount, &h.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &h, nil
}

func (s *Service) ListHashtagPosts(ctx context.Context, viewerID *uuid.UUID, rawName string, limit int, rawCursor string) (*PageResult, error) {
	norm := NormalizeHashtag(rawName)
	if norm == "" {
		return nil, fmt.Errorf("%w: invalid hashtag", ErrInvalidInput)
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

	args := []any{norm, viewerUUID}
	var sb strings.Builder
	sb.WriteString(`
		SELECT p.post_id, p.author_id, p.content, p.visibility, p.reply_to_post_id, p.quote_post_id, p.external_ref,
		       p.reply_count, p.like_count, p.repost_count, p.created_at, p.updated_at
		FROM hashtags h
		JOIN post_hashtags ph ON ph.hashtag_id = h.hashtag_id
		JOIN posts p ON p.post_id = ph.post_id
		JOIN users u ON u.user_id = p.author_id
		WHERE h.normalized_name = $1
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

// TrendingHashtags ranks hashtags by public post activity over the last 7 days, falling back to total post_count.
func (s *Service) TrendingHashtags(ctx context.Context, limit int) ([]Hashtag, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 30 {
		limit = 30
	}

	rows, err := s.db.Query(ctx, `
		WITH recent AS (
			SELECT ph.hashtag_id, COUNT(*)::bigint AS recent_count
			FROM post_hashtags ph
			JOIN posts p ON p.post_id = ph.post_id
			WHERE p.deleted_at IS NULL
			  AND p.visibility = 'public'
			  AND p.created_at >= NOW() - INTERVAL '7 days'
			GROUP BY ph.hashtag_id
		)
		SELECT h.hashtag_id, h.name, h.normalized_name, h.post_count,
		       COALESCE(r.recent_count, 0)::bigint AS recent_count, h.created_at
		FROM hashtags h
		LEFT JOIN recent r ON r.hashtag_id = h.hashtag_id
		WHERE h.post_count > 0
		ORDER BY COALESCE(r.recent_count, 0) DESC, h.post_count DESC, h.created_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Hashtag, 0, limit)
	for rows.Next() {
		var h Hashtag
		if err := rows.Scan(&h.HashtagID, &h.Name, &h.NormalizedName, &h.PostCount, &h.RecentCount, &h.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SearchPosts performs pg_trgm-backed normalized search across posts visible to viewerID.
func (s *Service) SearchPosts(ctx context.Context, viewerID *uuid.UUID, rawQuery string, limit int, rawCursor string) (*PageResult, error) {
	tokens := ParseSearchTokens(rawQuery)
	if len(tokens) == 0 {
		return nil, fmt.Errorf("%w: query is required", ErrInvalidInput)
	}
	if !HasTokenWithMinAlnum(tokens, 2) {
		return nil, fmt.Errorf("%w: query must include at least 2 letters or digits", ErrInvalidInput)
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

	searchCtx, cancel := context.WithTimeout(ctx, searchContextTimeout)
	defer cancel()

	tx, err := s.db.BeginTx(searchCtx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		if isTimeoutErr(err, searchCtx) {
			return nil, ErrSearchTimeout
		}
		return nil, err
	}
	defer tx.Rollback(context.Background())

	if _, err := tx.Exec(searchCtx, `SET LOCAL statement_timeout = '3500ms'`); err != nil {
		return nil, err
	}

	args := []any{viewerUUID}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	var sb strings.Builder
	sb.WriteString(`
		SELECT p.post_id, p.author_id, p.content, p.visibility, p.reply_to_post_id, p.quote_post_id, p.external_ref,
		       p.reply_count, p.like_count, p.repost_count, p.created_at, p.updated_at
		FROM posts p
		JOIN users u ON u.user_id = p.author_id
		WHERE p.deleted_at IS NULL
		  AND p.search_text <> ''
		  AND u.status = 'active'
		  AND (
		      p.visibility = 'public'
		      OR p.author_id = $1
		      OR (
		          $1 <> '00000000-0000-0000-0000-000000000000'::uuid
		          AND p.visibility = 'followers'
		          AND EXISTS(SELECT 1 FROM follows f WHERE f.follower_id = $1 AND f.following_id = p.author_id)
		      )
		  )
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

	for _, tok := range tokens {
		sb.WriteString(" AND p.search_text LIKE '%' || ")
		sb.WriteString(arg(EscapeLike(tok)))
		sb.WriteString(` || '%' ESCAPE '\'`)
	}
	if cur != nil {
		sb.WriteString(" AND (p.created_at, p.post_id) < (")
		sb.WriteString(arg(cur.CreatedAt))
		sb.WriteString(", ")
		sb.WriteString(arg(cur.PostID))
		sb.WriteString(")")
	}
	sb.WriteString(" ORDER BY p.created_at DESC, p.post_id DESC LIMIT ")
	sb.WriteString(arg(limit + 1))

	rows, err := tx.Query(searchCtx, sb.String(), args...)
	if err != nil {
		if isTimeoutErr(err, searchCtx) {
			return nil, ErrSearchTimeout
		}
		return nil, err
	}

	posts := make([]Post, 0, limit+1)
	for rows.Next() {
		var p Post
		if scanErr := scanPostBase(rows, &p); scanErr != nil {
			rows.Close()
			return nil, scanErr
		}
		posts = append(posts, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		if isTimeoutErr(err, searchCtx) {
			return nil, ErrSearchTimeout
		}
		return nil, err
	}
	_ = tx.Rollback(context.Background())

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

// SearchHashtags matches normalized hashtag names via pg_trgm, ranking prefix matches first.
func (s *Service) SearchHashtags(ctx context.Context, rawQuery string, limit int) ([]Hashtag, error) {
	norm := NormalizeHashtag(rawQuery)
	if norm == "" {
		return nil, fmt.Errorf("%w: query is required", ErrInvalidInput)
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}

	escaped := EscapeLike(norm)
	rows, err := s.db.Query(ctx, `
		SELECT hashtag_id, name, normalized_name, post_count, created_at
		FROM hashtags
		WHERE normalized_name LIKE '%' || $1 || '%' ESCAPE '\'
		ORDER BY (normalized_name LIKE $1 || '%' ESCAPE '\') DESC, post_count DESC, created_at DESC
		LIMIT $2
	`, escaped, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Hashtag, 0, limit)
	for rows.Next() {
		var h Hashtag
		if err := rows.Scan(&h.HashtagID, &h.Name, &h.NormalizedName, &h.PostCount, &h.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func isTimeoutErr(err error, ctx context.Context) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "57014"
}

type PopularCursor struct {
	Score     int64     `json:"s"`
	CreatedAt time.Time `json:"t"`
	PostID    uuid.UUID `json:"id"`
}

func EncodePopularCursor(score int64, t time.Time, id uuid.UUID) string {
	raw, _ := json.Marshal(PopularCursor{Score: score, CreatedAt: t.UTC(), PostID: id})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func DecodePopularCursor(encoded string) (*PopularCursor, error) {
	encoded = strings.TrimSpace(encoded)
	if encoded == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	var c PopularCursor
	if err := json.Unmarshal(raw, &c); err != nil || c.CreatedAt.IsZero() || c.PostID == uuid.Nil {
		return nil, ErrInvalidCursor
	}
	c.CreatedAt = c.CreatedAt.UTC()
	return &c, nil
}

func parseExploreWindowInterval(window string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "", "30d":
		return "30 days", nil
	case "7d":
		return "7 days", nil
	case "all":
		return "", nil
	default:
		return "", fmt.Errorf("%w: window must be 7d, 30d, or all", ErrInvalidInput)
	}
}

// ExploreFeedSorted serves latest chronological or engagement-ranked popular public posts.
func (s *Service) ExploreFeedSorted(ctx context.Context, viewerID *uuid.UUID, sortBy, window string, limit int, rawCursor string) (*PageResult, error) {
	sortBy = strings.ToLower(strings.TrimSpace(sortBy))
	if sortBy == "" || sortBy == "latest" {
		return s.ExploreFeed(ctx, viewerID, limit, rawCursor)
	}
	if sortBy != "popular" {
		return nil, fmt.Errorf("%w: sort must be latest or popular", ErrInvalidInput)
	}

	interval, err := parseExploreWindowInterval(window)
	if err != nil {
		return nil, err
	}

	limit = clampLimit(limit)
	cur, err := DecodePopularCursor(rawCursor)
	if err != nil {
		return nil, err
	}

	var viewerUUID uuid.UUID
	if viewerID != nil {
		viewerUUID = *viewerID
	}

	args := []any{viewerUUID}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	var sb strings.Builder
	sb.WriteString(`
		SELECT p.post_id, p.author_id, p.content, p.visibility, p.reply_to_post_id, p.quote_post_id, p.external_ref,
		       p.reply_count, p.like_count, p.repost_count, p.created_at, p.updated_at,
		       (p.like_count + p.repost_count * 2 + p.reply_count * 2)::bigint AS score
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
	if interval != "" {
		sb.WriteString(" AND p.created_at >= NOW() - INTERVAL '")
		sb.WriteString(interval)
		sb.WriteString("'")
	}
	if cur != nil {
		sb.WriteString(" AND ((p.like_count + p.repost_count * 2 + p.reply_count * 2), p.created_at, p.post_id) < (")
		sb.WriteString(arg(cur.Score))
		sb.WriteString(", ")
		sb.WriteString(arg(cur.CreatedAt))
		sb.WriteString(", ")
		sb.WriteString(arg(cur.PostID))
		sb.WriteString(")")
	}
	sb.WriteString(" ORDER BY (p.like_count + p.repost_count * 2 + p.reply_count * 2) DESC, p.created_at DESC, p.post_id DESC LIMIT ")
	sb.WriteString(arg(limit + 1))

	rows, err := s.db.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	posts := make([]Post, 0, limit+1)
	scores := make([]int64, 0, limit+1)
	for rows.Next() {
		var (
			p      Post
			extRaw []byte
			score  int64
		)
		if err := rows.Scan(
			&p.PostID, &p.AuthorID, &p.Content, &p.Visibility, &p.ReplyToPostID, &p.QuotePostID, &extRaw,
			&p.ReplyCount, &p.LikeCount, &p.RepostCount, &p.CreatedAt, &p.UpdatedAt, &score,
		); err != nil {
			return nil, err
		}
		p.ExternalRef = decodeExternalRef(extRaw)
		posts = append(posts, p)
		scores = append(scores, score)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	hasMore := len(posts) > limit
	var nextCursor string
	if hasMore {
		posts = posts[:limit]
		lastIdx := limit - 1
		nextCursor = EncodePopularCursor(scores[lastIdx], posts[lastIdx].CreatedAt, posts[lastIdx].PostID)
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

type SearchPostsFilter struct {
	Query    string
	Author   string
	HasMedia bool
	After    *time.Time
	Before   *time.Time
	Limit    int
	Cursor   string
}

// SearchPostsFiltered extends pg_trgm post search with author, has_media, and time-range filters.
func (s *Service) SearchPostsFiltered(ctx context.Context, viewerID *uuid.UUID, in SearchPostsFilter) (*PageResult, error) {
	authorNorm := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(in.Author), "@"))
	rawQuery := strings.TrimSpace(in.Query)

	hasOtherFilter := authorNorm != "" || in.HasMedia || in.After != nil || in.Before != nil

	var tokens []string
	if rawQuery != "" {
		tokens = ParseSearchTokens(rawQuery)
		if len(tokens) == 0 {
			return nil, fmt.Errorf("%w: query is required", ErrInvalidInput)
		}
		if !hasOtherFilter && !HasTokenWithMinAlnum(tokens, 2) {
			return nil, fmt.Errorf("%w: query must include at least 2 letters or digits", ErrInvalidInput)
		}
	} else if !hasOtherFilter {
		return nil, fmt.Errorf("%w: query or filter is required", ErrInvalidInput)
	}

	if in.After != nil && in.Before != nil && in.After.After(*in.Before) {
		return nil, fmt.Errorf("%w: after must be earlier than or equal to before", ErrInvalidInput)
	}

	limit := clampLimit(in.Limit)
	cur, err := DecodeCursor(in.Cursor)
	if err != nil {
		return nil, err
	}

	var viewerUUID uuid.UUID
	if viewerID != nil {
		viewerUUID = *viewerID
	}

	searchCtx, cancel := context.WithTimeout(ctx, searchContextTimeout)
	defer cancel()

	tx, err := s.db.BeginTx(searchCtx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		if isTimeoutErr(err, searchCtx) {
			return nil, ErrSearchTimeout
		}
		return nil, err
	}
	defer tx.Rollback(context.Background())

	if _, err := tx.Exec(searchCtx, `SET LOCAL statement_timeout = '3500ms'`); err != nil {
		return nil, err
	}

	args := []any{viewerUUID}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	var sb strings.Builder
	sb.WriteString(`
		SELECT p.post_id, p.author_id, p.content, p.visibility, p.reply_to_post_id, p.quote_post_id, p.external_ref,
		       p.reply_count, p.like_count, p.repost_count, p.created_at, p.updated_at
		FROM posts p
		JOIN users u ON u.user_id = p.author_id
		WHERE p.deleted_at IS NULL
		  AND u.status = 'active'
		  AND (
		      p.visibility = 'public'
		      OR p.author_id = $1
		      OR (
		          $1 <> '00000000-0000-0000-0000-000000000000'::uuid
		          AND p.visibility = 'followers'
		          AND EXISTS(SELECT 1 FROM follows f WHERE f.follower_id = $1 AND f.following_id = p.author_id)
		      )
		  )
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

	if len(tokens) > 0 {
		sb.WriteString(" AND p.search_text <> ''")
		for _, tok := range tokens {
			sb.WriteString(" AND p.search_text LIKE '%' || ")
			sb.WriteString(arg(EscapeLike(tok)))
			sb.WriteString(` || '%' ESCAPE '\'`)
		}
	}
	if authorNorm != "" {
		sb.WriteString(" AND u.normalized_username = ")
		sb.WriteString(arg(authorNorm))
	}
	if in.HasMedia {
		sb.WriteString(" AND EXISTS(SELECT 1 FROM post_media pm WHERE pm.post_id = p.post_id)")
	}
	if in.After != nil {
		sb.WriteString(" AND p.created_at >= ")
		sb.WriteString(arg(*in.After))
	}
	if in.Before != nil {
		sb.WriteString(" AND p.created_at <= ")
		sb.WriteString(arg(*in.Before))
	}
	if cur != nil {
		sb.WriteString(" AND (p.created_at, p.post_id) < (")
		sb.WriteString(arg(cur.CreatedAt))
		sb.WriteString(", ")
		sb.WriteString(arg(cur.PostID))
		sb.WriteString(")")
	}
	sb.WriteString(" ORDER BY p.created_at DESC, p.post_id DESC LIMIT ")
	sb.WriteString(arg(limit + 1))

	rows, err := tx.Query(searchCtx, sb.String(), args...)
	if err != nil {
		if isTimeoutErr(err, searchCtx) {
			return nil, ErrSearchTimeout
		}
		return nil, err
	}

	posts := make([]Post, 0, limit+1)
	for rows.Next() {
		var p Post
		if scanErr := scanPostBase(rows, &p); scanErr != nil {
			rows.Close()
			return nil, scanErr
		}
		posts = append(posts, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		if isTimeoutErr(err, searchCtx) {
			return nil, ErrSearchTimeout
		}
		return nil, err
	}
	_ = tx.Rollback(context.Background())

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
