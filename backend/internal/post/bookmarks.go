package post

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Bookmark saves postID into userID's private bookmarks idempotently.
func (s *Service) Bookmark(ctx context.Context, userID, postID uuid.UUID) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := s.ensurePostInteractableTx(ctx, tx, userID, postID); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO post_bookmarks (user_id, post_id)
		VALUES ($1, $2)
		ON CONFLICT (user_id, post_id) DO NOTHING
	`, userID, postID); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// Unbookmark removes postID from userID's bookmarks idempotently (works even if the post was later deleted).
func (s *Service) Unbookmark(ctx context.Context, userID, postID uuid.UUID) error {
	_, err := s.db.Exec(ctx, `
		DELETE FROM post_bookmarks
		WHERE user_id = $1 AND post_id = $2
	`, userID, postID)
	return err
}

// ListBookmarks returns posts bookmarked by viewerID, newest bookmark first.
func (s *Service) ListBookmarks(ctx context.Context, viewerID uuid.UUID, limit int, rawCursor string) (*PageResult, error) {
	limit = clampLimit(limit)
	cur, err := DecodeCursor(rawCursor)
	if err != nil {
		return nil, err
	}

	args := []any{viewerID}
	var sb strings.Builder
	sb.WriteString(`
		SELECT p.post_id, p.author_id, p.content, p.visibility, p.reply_to_post_id, p.quote_post_id, p.external_ref,
		       p.reply_count, p.like_count, p.repost_count, p.created_at, p.updated_at,
		       pb.created_at AS bookmarked_at
		FROM post_bookmarks pb
		JOIN posts p ON p.post_id = pb.post_id
		JOIN users u ON u.user_id = p.author_id
		WHERE pb.user_id = $1
		  AND p.deleted_at IS NULL
		  AND u.status = 'active'
		  AND (
		      p.visibility = 'public'
		      OR p.author_id = $1
		      OR (
		          p.visibility = 'followers'
		          AND EXISTS(SELECT 1 FROM follows f WHERE f.follower_id = $1 AND f.following_id = p.author_id)
		      )
		  )
		  AND NOT EXISTS(
		      SELECT 1 FROM user_blocks b
		      WHERE (b.blocker_id = $1 AND b.blocked_id = p.author_id)
		         OR (b.blocker_id = p.author_id AND b.blocked_id = $1)
		  )
	`)
	if cur != nil {
		args = append(args, cur.CreatedAt, cur.PostID)
		sb.WriteString(` AND (pb.created_at, pb.post_id) < ($2, $3)`)
	}
	args = append(args, limit+1)
	if cur != nil {
		sb.WriteString(` ORDER BY pb.created_at DESC, pb.post_id DESC LIMIT $4`)
	} else {
		sb.WriteString(` ORDER BY pb.created_at DESC, pb.post_id DESC LIMIT $2`)
	}

	rows, err := s.db.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	posts := make([]Post, 0, limit+1)
	bookmarkedAts := make([]time.Time, 0, limit+1)
	for rows.Next() {
		var (
			p      Post
			extRaw []byte
			bmAt   time.Time
		)
		if err := rows.Scan(
			&p.PostID, &p.AuthorID, &p.Content, &p.Visibility, &p.ReplyToPostID, &p.QuotePostID, &extRaw,
			&p.ReplyCount, &p.LikeCount, &p.RepostCount, &p.CreatedAt, &p.UpdatedAt, &bmAt,
		); err != nil {
			return nil, err
		}
		p.ExternalRef = decodeExternalRef(extRaw)
		posts = append(posts, p)
		bookmarkedAts = append(bookmarkedAts, bmAt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	hasMore := len(posts) > limit
	var nextCursor string
	if hasMore {
		posts = posts[:limit]
		lastIdx := limit - 1
		nextCursor = EncodeCursor(bookmarkedAts[lastIdx], posts[lastIdx].PostID)
	}
	if err := s.hydratePosts(ctx, &viewerID, posts); err != nil {
		return nil, err
	}
	return &PageResult{
		Items:      posts,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}
