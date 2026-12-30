package social

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"mgl-zuno-app/internal/events"
)

var (
	validReportTargets  = map[string]bool{"post": true, "user": true, "media": true}
	validReportReasons  = map[string]bool{"spam": true, "harassment": true, "misinformation": true, "illegal": true, "other": true}
	validReportStatuses = map[string]bool{"pending": true, "reviewed": true, "resolved": true, "dismissed": true}
)

type Report struct {
	ReportID            uuid.UUID `json:"report_id"`
	ReporterID          uuid.UUID `json:"reporter_id"`
	TargetType          string    `json:"target_type"`
	TargetID            uuid.UUID `json:"target_id"`
	Reason              string    `json:"reason"`
	Description         string    `json:"description,omitempty"`
	Status              string    `json:"status"`
	CreatedAt           time.Time `json:"created_at"`
	ReporterUsername    string    `json:"reporter_username,omitempty"`
	ReporterDisplayName string    `json:"reporter_display_name,omitempty"`
	TargetPreview       string    `json:"target_preview,omitempty"`
	TargetInactive      bool      `json:"target_inactive,omitempty"`
	UpdatedAt           time.Time `json:"updated_at"`
}

type CreateReportInput struct {
	TargetType  string    `json:"target_type"`
	TargetID    uuid.UUID `json:"target_id"`
	Reason      string    `json:"reason"`
	Description string    `json:"description,omitempty"`
}

type ResolveReportInput struct {
	Status string `json:"status"`           // reviewed | resolved | dismissed
	Action string `json:"action,omitempty"` // "" | "hide_post" | "disable_user"
}

type ReportListResult struct {
	Items      []Report
	NextCursor string
	HasMore    bool
}

func (s *Service) CreateReport(ctx context.Context, reporterID uuid.UUID, in CreateReportInput) (*Report, error) {
	in.TargetType = strings.ToLower(strings.TrimSpace(in.TargetType))
	in.Reason = strings.ToLower(strings.TrimSpace(in.Reason))
	in.Description = strings.TrimSpace(in.Description)

	if !validReportTargets[in.TargetType] || !validReportReasons[in.Reason] || in.TargetID == uuid.Nil {
		return nil, fmt.Errorf("%w: invalid target_type, target_id, or reason", ErrInvalidInput)
	}
	if utf8.RuneCountInString(in.Description) > 1000 {
		return nil, fmt.Errorf("%w: description exceeds 1000 characters", ErrInvalidInput)
	}
	if in.TargetType == "user" && in.TargetID == reporterID {
		return nil, fmt.Errorf("%w: cannot report yourself", ErrInvalidInput)
	}

	// Verify target exists.
	var exists bool
	var err error
	switch in.TargetType {
	case "post":
		err = s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM posts WHERE post_id = $1 AND deleted_at IS NULL)`, in.TargetID).Scan(&exists)
	case "user":
		err = s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE user_id = $1)`, in.TargetID).Scan(&exists)
	case "media":
		err = s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM post_media WHERE id = $1)`, in.TargetID).Scan(&exists)
	}
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}

	rep := &Report{
		ReportID:    uuid.New(),
		ReporterID:  reporterID,
		TargetType:  in.TargetType,
		TargetID:    in.TargetID,
		Reason:      in.Reason,
		Description: in.Description,
		Status:      "pending",
	}
	err = s.db.QueryRow(ctx, `
		INSERT INTO reports (report_id, reporter_id, target_type, target_id, reason, description, status)
		VALUES ($1, $2, $3, $4, $5, $6, 'pending')
		RETURNING created_at, updated_at
	`, rep.ReportID, rep.ReporterID, rep.TargetType, rep.TargetID, rep.Reason, rep.Description).Scan(
		&rep.CreatedAt, &rep.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return rep, nil
}

func (s *Service) ListReports(ctx context.Context, status string, limit int, rawCursor string) (*ReportListResult, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "" && !validReportStatuses[status] {
		return nil, fmt.Errorf("%w: invalid status filter", ErrInvalidInput)
	}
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

	args := []any{status}
	var sb strings.Builder
	sb.WriteString(`
		SELECT r.report_id, r.reporter_id,
		       COALESCE(ru.username, ''), COALESCE(ru.display_name, ''),
		       r.target_type, r.target_id,
		       CASE
		           WHEN r.target_type = 'post' THEN COALESCE(LEFT(tp.content, 120), '')
		           WHEN r.target_type = 'user' THEN COALESCE('@' || tu.username || ' ' || tu.display_name, '')
		           WHEN r.target_type = 'media' THEN COALESCE(LEFT(mp.content, 120), '')
		           ELSE ''
		       END AS target_preview,
		       CASE
		           WHEN r.target_type = 'post' THEN COALESCE(tp.deleted_at IS NOT NULL, TRUE)
		           WHEN r.target_type = 'user' THEN COALESCE(tu.status <> 'active', TRUE)
		           WHEN r.target_type = 'media' THEN COALESCE(mp.deleted_at IS NOT NULL, TRUE)
		           ELSE FALSE
		       END AS target_inactive,
		       r.reason, r.description, r.status, r.created_at, r.updated_at
		FROM reports r
		LEFT JOIN users ru ON ru.user_id = r.reporter_id
		LEFT JOIN posts tp ON r.target_type = 'post' AND tp.post_id = r.target_id
		LEFT JOIN users tu ON r.target_type = 'user' AND tu.user_id = r.target_id
		LEFT JOIN post_media pm ON r.target_type = 'media' AND pm.id = r.target_id
		LEFT JOIN posts mp ON r.target_type = 'media' AND mp.post_id = pm.post_id
		WHERE ($1 = '' OR r.status = $1)
	`)
	if cur != nil {
		args = append(args, cur.CreatedAt, cur.UserID)
		sb.WriteString(` AND (r.created_at, r.report_id) < ($2, $3)`)
	}
	args = append(args, limit+1)
	if cur != nil {
		sb.WriteString(` ORDER BY r.created_at DESC, r.report_id DESC LIMIT $4`)
	} else {
		sb.WriteString(` ORDER BY r.created_at DESC, r.report_id DESC LIMIT $2`)
	}

	rows, err := s.db.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Report, 0, limit+1)
	for rows.Next() {
		var r Report
		if err := rows.Scan(
			&r.ReportID, &r.ReporterID,
			&r.ReporterUsername, &r.ReporterDisplayName,
			&r.TargetType, &r.TargetID,
			&r.TargetPreview, &r.TargetInactive,
			&r.Reason, &r.Description, &r.Status, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	hasMore := len(items) > limit
	var nextCursor string
	if hasMore {
		items = items[:limit]
		last := items[len(items)-1]
		nextCursor = encodeFollowCursor(last.CreatedAt, last.ReportID)
	}
	return &ReportListResult{
		Items:      items,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

// ResolveReport updates report status and optionally hides the offending post or disables the offending user.
func (s *Service) ResolveReport(ctx context.Context, reportID uuid.UUID, in ResolveReportInput) (*Report, error) {
	status := strings.ToLower(strings.TrimSpace(in.Status))
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if status != "reviewed" && status != "resolved" && status != "dismissed" {
		return nil, fmt.Errorf("%w: status must be reviewed, resolved, or dismissed", ErrInvalidInput)
	}
	if action != "" && action != "hide_post" && action != "disable_user" {
		return nil, fmt.Errorf("%w: unsupported moderation action", ErrInvalidInput)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var rep Report
	err = tx.QueryRow(ctx, `
		UPDATE reports
		SET status = $2, updated_at = NOW()
		WHERE report_id = $1
		RETURNING report_id, reporter_id, target_type, target_id, reason, description, status, created_at, updated_at
	`, reportID, status).Scan(
		&rep.ReportID, &rep.ReporterID, &rep.TargetType, &rep.TargetID,
		&rep.Reason, &rep.Description, &rep.Status, &rep.CreatedAt, &rep.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	var (
		disabledUserID uuid.UUID
		enqueuedEvent  bool
	)

	switch action {
	case "hide_post":
		targetPostID := rep.TargetID
		if rep.TargetType == "media" {
			err := tx.QueryRow(ctx, `SELECT post_id FROM post_media WHERE id = $1`, rep.TargetID).Scan(&targetPostID)
			if errors.Is(err, pgx.ErrNoRows) {
				targetPostID = uuid.Nil
			} else if err != nil {
				return nil, err
			}
		} else if rep.TargetType != "post" {
			return nil, fmt.Errorf("%w: hide_post requires a post or media report", ErrInvalidInput)
		}

		if targetPostID != uuid.Nil {
			var (
				authorID  uuid.UUID
				replyTo   *uuid.UUID
				rootPost  *uuid.UUID
				rootReply *uuid.UUID
				quoteTo   *uuid.UUID
			)
			err := tx.QueryRow(ctx, `
				UPDATE posts
				SET deleted_at = NOW(), search_text = '', updated_at = NOW()
				WHERE post_id = $1 AND deleted_at IS NULL
				RETURNING author_id, reply_to_post_id, root_post_id, root_reply_id, quote_post_id
			`, targetPostID).Scan(&authorID, &replyTo, &rootPost, &rootReply, &quoteTo)
			if err == nil {
				if _, err := tx.Exec(ctx, `
					UPDATE users SET post_count = GREATEST(post_count - 1, 0), updated_at = NOW()
					WHERE user_id = $1
				`, authorID); err != nil {
					return nil, err
				}
				if replyTo != nil {
					idSet := map[uuid.UUID]struct{}{}
					if rootReply != nil && *rootReply != uuid.Nil {
						idSet[*rootReply] = struct{}{}
					}
					if rootPost != nil && *rootPost != uuid.Nil {
						idSet[*rootPost] = struct{}{}
					}
					if len(idSet) == 0 {
						idSet[*replyTo] = struct{}{}
					}
					parentIDs := make([]uuid.UUID, 0, len(idSet))
					for pid := range idSet {
						parentIDs = append(parentIDs, pid)
					}
					if _, err := tx.Exec(ctx, `
						UPDATE posts
						SET reply_count = GREATEST(reply_count - 1, 0), updated_at = NOW()
						WHERE post_id IN (
							SELECT post_id FROM posts WHERE post_id = ANY($1) ORDER BY post_id FOR UPDATE
						)
					`, parentIDs); err != nil {
						return nil, err
					}
				}
				if quoteTo != nil {
					if _, err := tx.Exec(ctx, `
						UPDATE posts SET repost_count = GREATEST(repost_count - 1, 0), updated_at = NOW()
						WHERE post_id = $1
					`, *quoteTo); err != nil {
						return nil, err
					}
				}
				if _, err := tx.Exec(ctx, `DELETE FROM post_mentions WHERE post_id = $1`, targetPostID); err != nil {
					return nil, err
				}

				tagRows, err := tx.Query(ctx, `
					DELETE FROM post_hashtags WHERE post_id = $1 RETURNING hashtag_id
				`, targetPostID)
				if err != nil {
					return nil, err
				}
				var tagIDs []uuid.UUID
				for tagRows.Next() {
					var tid uuid.UUID
					if scanErr := tagRows.Scan(&tid); scanErr != nil {
						tagRows.Close()
						return nil, scanErr
					}
					tagIDs = append(tagIDs, tid)
				}
				tagRows.Close()
				if err := tagRows.Err(); err != nil {
					return nil, err
				}
				if len(tagIDs) > 0 {
					if _, err := tx.Exec(ctx, `
						UPDATE hashtags SET post_count = GREATEST(post_count - 1, 0)
						WHERE hashtag_id IN (
							SELECT hashtag_id FROM hashtags WHERE hashtag_id = ANY($1) ORDER BY hashtag_id FOR UPDATE
						)
					`, tagIDs); err != nil {
						return nil, err
					}
				}

				if s.pub != nil {
					if err := s.pub.Enqueue(ctx, tx, events.SubjectPostDeleted, map[string]any{
						"post_id":   targetPostID,
						"author_id": authorID,
						"moderated": true,
					}); err != nil {
						return nil, err
					}
					enqueuedEvent = true
				}
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		}

	case "disable_user":
		targetUserID := rep.TargetID
		if rep.TargetType == "post" {
			if err := tx.QueryRow(ctx, `SELECT author_id FROM posts WHERE post_id = $1`, rep.TargetID).Scan(&targetUserID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		} else if rep.TargetType == "media" {
			if err := tx.QueryRow(ctx, `SELECT owner_id FROM post_media WHERE id = $1`, rep.TargetID).Scan(&targetUserID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		}
		if targetUserID != uuid.Nil {
			if _, err := tx.Exec(ctx, `UPDATE users SET status = 'disabled', updated_at = NOW() WHERE user_id = $1`, targetUserID); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id = $1`, targetUserID); err != nil {
				return nil, err
			}
			disabledUserID = targetUserID
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	if enqueuedEvent && s.pub != nil {
		s.pub.Notify()
	}
	if disabledUserID != uuid.Nil && s.invalidator != nil {
		s.invalidator.InvalidateUser(disabledUserID)
	}
	return &rep, nil
}
