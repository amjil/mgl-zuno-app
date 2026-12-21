package social

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

type MutedUser struct {
	UserID      uuid.UUID `json:"user_id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	AvatarURL   string    `json:"avatar_url,omitempty"`
	MutedAt     time.Time `json:"muted_at"`
}

type MuteListResult struct {
	Items      []MutedUser
	NextCursor string
	HasMore    bool
}

// Mute hides mutedID's posts from muterID's feeds and search without removing follows or notifying mutedID.
func (s *Service) Mute(ctx context.Context, muterID, mutedID uuid.UUID) error {
	if muterID == uuid.Nil || mutedID == uuid.Nil || muterID == mutedID {
		return ErrInvalidInput
	}

	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE user_id = $1)`, mutedID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}

	_, err := s.db.Exec(ctx, `
		INSERT INTO user_mutes (muter_id, muted_id)
		VALUES ($1, $2)
		ON CONFLICT (muter_id, muted_id) DO NOTHING
	`, muterID, mutedID)
	return err
}

func (s *Service) Unmute(ctx context.Context, muterID, mutedID uuid.UUID) error {
	if muterID == uuid.Nil || mutedID == uuid.Nil || muterID == mutedID {
		return ErrInvalidInput
	}
	_, err := s.db.Exec(ctx, `
		DELETE FROM user_mutes
		WHERE muter_id = $1 AND muted_id = $2
	`, muterID, mutedID)
	return err
}

func (s *Service) ListMutes(ctx context.Context, muterID uuid.UUID, limit int, rawCursor string) (*MuteListResult, error) {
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

	args := []any{muterID}
	var sb strings.Builder
	sb.WriteString(`
		SELECT u.user_id, u.username, u.display_name, u.avatar_file_id, m.created_at
		FROM user_mutes m
		JOIN users u ON u.user_id = m.muted_id
		WHERE m.muter_id = $1
	`)
	if cur != nil {
		args = append(args, cur.CreatedAt, cur.UserID)
		sb.WriteString(` AND (m.created_at, u.user_id) < ($2, $3)`)
	}
	args = append(args, limit+1)
	if cur != nil {
		sb.WriteString(` ORDER BY m.created_at DESC, u.user_id DESC LIMIT $4`)
	} else {
		sb.WriteString(` ORDER BY m.created_at DESC, u.user_id DESC LIMIT $2`)
	}

	rows, err := s.db.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]MutedUser, 0, limit+1)
	for rows.Next() {
		var (
			u        MutedUser
			avatarID *uuid.UUID
		)
		if err := rows.Scan(&u.UserID, &u.Username, &u.DisplayName, &avatarID, &u.MutedAt); err != nil {
			return nil, err
		}
		if s.storage != nil && avatarID != nil {
			u.AvatarURL = s.storage.BuildImageURL(*avatarID, "thumbnail", &muterID, false)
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
		nextCursor = encodeFollowCursor(last.MutedAt, last.UserID)
	}
	return &MuteListResult{
		Items:      items,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}
