package social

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
	"github.com/jackc/pgx/v5/pgxpool"

	"mgl-zuno-app/internal/events"
	"mgl-zuno-app/internal/storageclient"
)

const (
	DefaultPageLimit = 20
	MaxPageLimit     = 50
)

var (
	ErrInvalidInput  = errors.New("invalid input")
	ErrForbidden     = errors.New("forbidden")
	ErrNotFound      = errors.New("not found")
	ErrInvalidCursor = errors.New("invalid pagination cursor")
)

type UserCard struct {
	UserID         uuid.UUID  `json:"user_id"`
	Username       string     `json:"username"`
	DisplayName    string     `json:"display_name"`
	Bio            string     `json:"bio"`
	AvatarFileID   *uuid.UUID `json:"avatar_file_id,omitempty"`
	AvatarURL      string     `json:"avatar_url,omitempty"`
	FollowerCount  int64      `json:"follower_count"`
	FollowingCount int64      `json:"following_count"`
	IsFollowing    bool       `json:"is_following,omitempty"`
	FollowedAt     time.Time  `json:"followed_at"`
}

type ListResult struct {
	Items      []UserCard
	NextCursor string
	HasMore    bool
}

type followCursor struct {
	CreatedAt time.Time `json:"t"`
	UserID    uuid.UUID `json:"id"`
}

type TokenInvalidator interface {
	InvalidateUser(userID uuid.UUID)
}

type Service struct {
	db          *pgxpool.Pool
	storage     storageclient.Client
	invalidator TokenInvalidator
	pub         *events.Publisher
}

func NewService(db *pgxpool.Pool, storage storageclient.Client, invalidator TokenInvalidator, pub *events.Publisher) *Service {
	return &Service{db: db, storage: storage, invalidator: invalidator, pub: pub}
}

// Follow creates a unidirectional follow relationship idempotently and updates counters atomically.
func (s *Service) Follow(ctx context.Context, followerID, followingID uuid.UUID) (bool, error) {
	if followerID == uuid.Nil || followingID == uuid.Nil || followerID == followingID {
		return false, ErrInvalidInput
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	var targetActive bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM users WHERE user_id = $1 AND status = 'active')
	`, followingID).Scan(&targetActive); err != nil {
		return false, err
	}
	if !targetActive {
		return false, ErrNotFound
	}

	// Blocked users cannot follow each other in either direction.
	var blocked bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM user_blocks
			WHERE (blocker_id = $1 AND blocked_id = $2)
			   OR (blocker_id = $2 AND blocked_id = $1)
		)
	`, followerID, followingID).Scan(&blocked); err != nil {
		return false, err
	}
	if blocked {
		return false, ErrForbidden
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO follows (follower_id, following_id)
		VALUES ($1, $2)
		ON CONFLICT (follower_id, following_id) DO NOTHING
	`, followerID, followingID)
	if err != nil {
		return false, err
	}
	created := tag.RowsAffected() > 0

	var pending *events.NotificationDispatch
	if created {
		if err := updateFollowCountersTx(ctx, tx, followerID, followingID, 1); err != nil {
			return false, err
		}
		if s.pub != nil {
			if err := s.pub.Enqueue(ctx, tx, events.SubjectSocialFollowed, map[string]any{
				"follower_id":  followerID,
				"following_id": followingID,
			}); err != nil {
				return false, err
			}
			var actorName, actorUsername string
			_ = tx.QueryRow(ctx, `
				SELECT COALESCE(NULLIF(BTRIM(display_name), ''), username), username
				FROM users WHERE user_id = $1
			`, followerID).Scan(&actorName, &actorUsername)
			req := events.NotificationDispatch{
				NotificationType: "social.follow",
				RecipientUserIDs: []uuid.UUID{followingID},
				ActorID:          &followerID,
				Target:           &events.NotificationTarget{Type: "user", ID: followerID.String()},
				Title:            events.FormatTitle(strings.TrimSpace(actorName), "ᠴᠢᠮᠠᠢ ᠳᠠᠭᠠᠪᠠ"),
				DeepLink:         "/u/" + actorUsername,
				DedupKey:         fmt.Sprintf("zuno:follow:%s:%s", followerID, followingID),
			}
			queued, err := s.pub.EnqueueNotification(ctx, tx, req)
			if err != nil {
				return false, err
			}
			if !queued {
				pending = &req
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	if s.pub != nil {
		s.pub.Notify()
		if pending != nil {
			s.pub.DispatchNotificationHTTP(*pending)
		}
	}
	return created, nil
}

// Unfollow removes an existing follow relationship idempotently and decrements counters atomically.
func (s *Service) Unfollow(ctx context.Context, followerID, followingID uuid.UUID) (bool, error) {
	if followerID == uuid.Nil || followingID == uuid.Nil || followerID == followingID {
		return false, ErrInvalidInput
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		DELETE FROM follows
		WHERE follower_id = $1 AND following_id = $2
	`, followerID, followingID)
	if err != nil {
		return false, err
	}
	removed := tag.RowsAffected() > 0

	if removed {
		if err := updateFollowCountersTx(ctx, tx, followerID, followingID, -1); err != nil {
			return false, err
		}
		if s.pub != nil {
			if err := s.pub.Enqueue(ctx, tx, events.SubjectSocialUnfollowed, map[string]any{
				"follower_id":  followerID,
				"following_id": followingID,
			}); err != nil {
				return false, err
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	if s.pub != nil {
		s.pub.Notify()
	}
	return removed, nil
}

func (s *Service) ListFollowers(ctx context.Context, viewerID *uuid.UUID, targetUserID uuid.UUID, limit int, rawCursor string) (*ListResult, error) {
	return s.listFollowGraph(ctx, viewerID, targetUserID, true, limit, rawCursor)
}

func (s *Service) ListFollowing(ctx context.Context, viewerID *uuid.UUID, targetUserID uuid.UUID, limit int, rawCursor string) (*ListResult, error) {
	return s.listFollowGraph(ctx, viewerID, targetUserID, false, limit, rawCursor)
}

func (s *Service) listFollowGraph(
	ctx context.Context,
	viewerID *uuid.UUID,
	targetUserID uuid.UUID,
	followers bool,
	limit int,
	rawCursor string,
) (*ListResult, error) {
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

	// Hide follow graph if target blocked the viewer or vice versa.
	if viewerID != nil && *viewerID != uuid.Nil && *viewerID != targetUserID {
		var blocked bool
		if err := s.db.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM user_blocks
				WHERE (blocker_id = $1 AND blocked_id = $2)
				   OR (blocker_id = $2 AND blocked_id = $1)
			)
		`, *viewerID, targetUserID).Scan(&blocked); err != nil {
			return nil, err
		}
		if blocked {
			return &ListResult{Items: []UserCard{}}, nil
		}
	}

	var viewerUUID uuid.UUID
	if viewerID != nil {
		viewerUUID = *viewerID
	}

	joinCol := "f.follower_id"
	whereCol := "f.following_id"
	if !followers {
		joinCol = "f.following_id"
		whereCol = "f.follower_id"
	}

	args := []any{targetUserID, viewerUUID}
	var sb strings.Builder
	sb.WriteString(`
		SELECT u.user_id, u.username, u.display_name, u.bio, u.avatar_file_id,
		       u.follower_count, u.following_count, f.created_at,
		       CASE WHEN $2::uuid = '00000000-0000-0000-0000-000000000000'::uuid THEN FALSE
		            ELSE EXISTS(SELECT 1 FROM follows vf WHERE vf.follower_id = $2 AND vf.following_id = u.user_id)
		       END AS is_following
		FROM follows f
		JOIN users u ON u.user_id = `)
	sb.WriteString(joinCol)
	sb.WriteString(`
		WHERE `)
	sb.WriteString(whereCol)
	sb.WriteString(` = $1
		  AND u.status = 'active'
		  AND (
		      $2::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR NOT EXISTS(
		          SELECT 1 FROM user_blocks b
		          WHERE (b.blocker_id = $2 AND b.blocked_id = u.user_id)
		             OR (b.blocker_id = u.user_id AND b.blocked_id = $2)
		      )
		  )
	`)

	if cur != nil {
		args = append(args, cur.CreatedAt, cur.UserID)
		sb.WriteString(` AND (f.created_at, u.user_id) < ($3, $4)`)
	}
	args = append(args, limit+1)
	if cur != nil {
		sb.WriteString(` ORDER BY f.created_at DESC, u.user_id DESC LIMIT $5`)
	} else {
		sb.WriteString(` ORDER BY f.created_at DESC, u.user_id DESC LIMIT $3`)
	}

	rows, err := s.db.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]UserCard, 0, limit)
	for rows.Next() {
		var u UserCard
		if err := rows.Scan(
			&u.UserID, &u.Username, &u.DisplayName, &u.Bio, &u.AvatarFileID,
			&u.FollowerCount, &u.FollowingCount, &u.FollowedAt, &u.IsFollowing,
		); err != nil {
			return nil, err
		}
		if s.storage != nil && u.AvatarFileID != nil {
			u.AvatarURL = s.storage.BuildImageURL(*u.AvatarFileID, "thumbnail", viewerID, false)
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
		nextCursor = encodeFollowCursor(last.FollowedAt, last.UserID)
	}
	return &ListResult{
		Items:      items,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

// updateFollowCountersTx locks and updates the two user rows in ascending UUID order
// to eliminate deadlocks when two users follow/unfollow each other concurrently.
func updateFollowCountersTx(ctx context.Context, tx pgx.Tx, followerID, followingID uuid.UUID, delta int64) error {
	updateFollower := func() error {
		_, err := tx.Exec(ctx, `
			UPDATE users
			SET following_count = GREATEST(following_count + $2, 0), updated_at = NOW()
			WHERE user_id = $1
		`, followerID, delta)
		return err
	}
	updateFollowing := func() error {
		_, err := tx.Exec(ctx, `
			UPDATE users
			SET follower_count = GREATEST(follower_count + $2, 0), updated_at = NOW()
			WHERE user_id = $1
		`, followingID, delta)
		return err
	}

	if followerID.String() < followingID.String() {
		if err := updateFollower(); err != nil {
			return err
		}
		return updateFollowing()
	}
	if err := updateFollowing(); err != nil {
		return err
	}
	return updateFollower()
}

func encodeFollowCursor(t time.Time, id uuid.UUID) string {
	raw, _ := json.Marshal(followCursor{CreatedAt: t.UTC(), UserID: id})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeFollowCursor(raw string) (*followCursor, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	buf, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	var c followCursor
	if err := json.Unmarshal(buf, &c); err != nil || c.CreatedAt.IsZero() || c.UserID == uuid.Nil {
		return nil, ErrInvalidCursor
	}
	c.CreatedAt = c.CreatedAt.UTC()
	return &c, nil
}
