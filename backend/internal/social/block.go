package social

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

type BlockedUser struct {
	UserID      uuid.UUID `json:"user_id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	AvatarURL   string    `json:"avatar_url,omitempty"`
	BlockedAt   time.Time `json:"blocked_at"`
}

type BlockListResult struct {
	Items      []BlockedUser
	NextCursor string
	HasMore    bool
}

// Block creates a block record idempotently and severs follow links in both directions atomically.
func (s *Service) Block(ctx context.Context, blockerID, blockedID uuid.UUID) error {
	if blockerID == uuid.Nil || blockedID == uuid.Nil || blockerID == blockedID {
		return ErrInvalidInput
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE user_id = $1)`, blockedID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO user_blocks (blocker_id, blocked_id)
		VALUES ($1, $2)
		ON CONFLICT (blocker_id, blocked_id) DO NOTHING
	`, blockerID, blockedID); err != nil {
		return err
	}

	// Sever blocker -> blocked follow if present
	tag1, err := tx.Exec(ctx, `
		DELETE FROM follows WHERE follower_id = $1 AND following_id = $2
	`, blockerID, blockedID)
	if err != nil {
		return err
	}
	if tag1.RowsAffected() > 0 {
		if err := updateFollowCountersTx(ctx, tx, blockerID, blockedID, -1); err != nil {
			return err
		}
	}

	// Sever blocked -> blocker follow if present
	tag2, err := tx.Exec(ctx, `
		DELETE FROM follows WHERE follower_id = $1 AND following_id = $2
	`, blockedID, blockerID)
	if err != nil {
		return err
	}
	if tag2.RowsAffected() > 0 {
		if err := updateFollowCountersTx(ctx, tx, blockedID, blockerID, -1); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

func (s *Service) Unblock(ctx context.Context, blockerID, blockedID uuid.UUID) error {
	if blockerID == uuid.Nil || blockedID == uuid.Nil || blockerID == blockedID {
		return ErrInvalidInput
	}
	_, err := s.db.Exec(ctx, `
		DELETE FROM user_blocks
		WHERE blocker_id = $1 AND blocked_id = $2
	`, blockerID, blockedID)
	return err
}

func (s *Service) ListBlocks(ctx context.Context, blockerID uuid.UUID, limit int, rawCursor string) (*BlockListResult, error) {
	if limit <= 0 {
		limit = DefaultPageLimit
	}
	if limit > MaxPageLimit {
		limit = MaxPageLimit
	}
	cur, err := decodeFollowCursor(rawCursor)
	if err != nil {
		return nil, err
	}

	args := []any{blockerID}
	var sb strings.Builder
	sb.WriteString(`
		SELECT u.user_id, u.username, u.display_name, u.avatar_file_id, b.created_at
		FROM user_blocks b
		JOIN users u ON u.user_id = b.blocked_id
		WHERE b.blocker_id = $1
	`)
	if cur != nil {
		args = append(args, cur.CreatedAt, cur.UserID)
		sb.WriteString(` AND (b.created_at, u.user_id) < ($2, $3)`)
	}
	args = append(args, limit+1)
	if cur != nil {
		sb.WriteString(` ORDER BY b.created_at DESC, u.user_id DESC LIMIT $4`)
	} else {
		sb.WriteString(` ORDER BY b.created_at DESC, u.user_id DESC LIMIT $2`)
	}

	rows, err := s.db.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]BlockedUser, 0, limit+1)
	for rows.Next() {
		var (
			u        BlockedUser
			avatarID *uuid.UUID
		)
		if err := rows.Scan(&u.UserID, &u.Username, &u.DisplayName, &avatarID, &u.BlockedAt); err != nil {
			return nil, err
		}
		if s.storage != nil && avatarID != nil {
			u.AvatarURL = s.storage.BuildImageURL(*avatarID, "thumbnail", &blockerID, false)
		}
		items = append(items, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	hasMore := len(items) > limit
	var nextCursor string
	if hasMore {
		items = items[:limit]
		last := items[len(items)-1]
		nextCursor = encodeFollowCursor(last.BlockedAt, last.UserID)
	}
	return &BlockListResult{
		Items:      items,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}
