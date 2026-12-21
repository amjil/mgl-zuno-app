package group

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mgl-zuno-app/internal/messagingauthz"
)

const (
	maxTitleRunes    = 100
	maxUpstreamBytes = 64 << 10
	appKeyZuno       = "zuno"
	cleanupTxTimeout = 5 * time.Second
)

var (
	ErrInvalidInput         = errors.New("invalid input")
	ErrForbidden            = errors.New("forbidden")
	ErrNotFound             = errors.New("group not found")
	ErrQuotaExceeded        = errors.New("group creation limit reached")
	ErrMemberLimitExceeded  = errors.New("group member limit exceeded")
	ErrGroupNotEmpty        = errors.New("remove other members before dissolving this group")
	ErrMessagingUnavailable = errors.New("messaging service unavailable")
)

type Quota struct {
	MaxGroups int  `json:"max_groups"`
	Used      int  `json:"used"`
	Remaining int  `json:"remaining"`
	CanCreate bool `json:"can_create"`
}

type Group struct {
	GroupID        uuid.UUID `json:"group_id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	CreatorID      uuid.UUID `json:"creator_id"`
	Title          string    `json:"title"`
	CreatedAt      time.Time `json:"created_at"`
}

type CreateInput struct {
	Title     string      `json:"title"`
	MemberIDs []uuid.UUID `json:"member_ids,omitempty"`
}

type GroupAuthzSigner interface {
	SignGroupCreate(userID uuid.UUID) (*messagingauthz.MintResult, error)
}

type Service struct {
	db                *pgxpool.Pool
	messagingEndpoint string
	authzSigner       GroupAuthzSigner
	maxGroupsPerUser  int
	maxGroupMembers   int
	httpClient        *http.Client
}

func NewService(
	db *pgxpool.Pool,
	messagingEndpoint string,
	authzSigner GroupAuthzSigner,
	maxGroupsPerUser int,
	maxGroupMembers int,
) *Service {
	if maxGroupsPerUser < 0 {
		maxGroupsPerUser = 0
	}
	if maxGroupMembers <= 1 {
		maxGroupMembers = 50
	}
	return &Service{
		db:                db,
		messagingEndpoint: strings.TrimRight(strings.TrimSpace(messagingEndpoint), "/"),
		authzSigner:       authzSigner,
		maxGroupsPerUser:  maxGroupsPerUser,
		maxGroupMembers:   maxGroupMembers,
		httpClient:        &http.Client{Timeout: 6 * time.Second},
	}
}

// GetQuota returns the user's configured group creation cap and current usage.
// Expired 'creating' placeholders older than 5 minutes are ignored so abandoned
// reservations cannot permanently consume the user's group quota.
func (s *Service) GetQuota(ctx context.Context, userID uuid.UUID) (*Quota, error) {
	var used int
	if err := s.db.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM groups
		WHERE creator_id = $1
		  AND (status = 'active' OR (status = 'creating' AND created_at > NOW() - INTERVAL '5 minutes'))
	`, userID).Scan(&used); err != nil {
		return nil, err
	}
	return computeQuota(s.maxGroupsPerUser, used), nil
}

// ListCreatedBy returns active groups created by userID (used by UI to show dissolve/ownership cues).
func (s *Service) ListCreatedBy(ctx context.Context, userID uuid.UUID) ([]Group, error) {
	rows, err := s.db.Query(ctx, `
		SELECT group_id, conversation_id, creator_id, title, created_at
		FROM groups
		WHERE creator_id = $1 AND status = 'active' AND conversation_id IS NOT NULL
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Group, 0)
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.GroupID, &g.ConversationID, &g.CreatorID, &g.Title, &g.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Create validates title, invited members, and configurable quota using reserve-then-confirm,
// then provisions the group conversation in mgl-messaging under the creator's identity.
func (s *Service) Create(ctx context.Context, creatorID uuid.UUID, bearerToken string, in CreateInput) (*Group, error) {
	if s.messagingEndpoint == "" || strings.TrimSpace(bearerToken) == "" {
		return nil, ErrMessagingUnavailable
	}

	title := strings.TrimSpace(in.Title)
	if title == "" || utf8.RuneCountInString(title) > maxTitleRunes {
		return nil, fmt.Errorf("%w: group title must be 1..%d characters", ErrInvalidInput, maxTitleRunes)
	}

	// Deduplicate invited members and exclude the creator (creator is automatically owner).
	seen := map[uuid.UUID]struct{}{creatorID: {}}
	members := make([]uuid.UUID, 0, len(in.MemberIDs))
	for _, id := range in.MemberIDs {
		if id == uuid.Nil {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		members = append(members, id)
	}
	if len(members)+1 > s.maxGroupMembers {
		return nil, fmt.Errorf("%w: at most %d members allowed", ErrMemberLimitExceeded, s.maxGroupMembers)
	}

	if err := s.validateInvitedMembers(ctx, creatorID, members); err != nil {
		return nil, err
	}

	// Step 1: Reserve a quota slot atomically inside a short DB transaction (no network I/O held under lock).
	groupID := uuid.New()
	createdAt, err := s.reserveQuotaSlot(ctx, groupID, creatorID, title)
	if err != nil {
		return nil, err
	}

	// Step 2: Provision the backing group conversation in mgl-messaging.
	convID, err := s.createMessagingGroup(ctx, creatorID, bearerToken, title, members)
	if err != nil {
		s.releaseReservation(groupID)
		return nil, err
	}

	// Step 3: Confirm the reservation with the returned conversation_id.
	finCtx, cancel := context.WithTimeout(context.Background(), cleanupTxTimeout)
	defer cancel()
	if _, err := s.db.Exec(finCtx, `
		UPDATE groups
		SET conversation_id = $2, status = 'active', updated_at = NOW()
		WHERE group_id = $1
	`, groupID, convID); err != nil {
		return nil, err
	}

	return &Group{
		GroupID:        groupID,
		ConversationID: convID,
		CreatorID:      creatorID,
		Title:          title,
		CreatedAt:      createdAt,
	}, nil
}

// Dissolve lets the original creator archive an empty group in Zuno after leaving in mgl-messaging,
// freeing their creation quota slot. The actor must still be the sole remaining owner; transferring
// ownership then leaving cannot reclaim the quota while other members remain.
func (s *Service) Dissolve(ctx context.Context, actorID, convID uuid.UUID, bearerToken string) error {
	if s.messagingEndpoint == "" || strings.TrimSpace(bearerToken) == "" {
		return ErrMessagingUnavailable
	}

	var creatorID uuid.UUID
	err := s.db.QueryRow(ctx, `
		SELECT creator_id
		FROM groups
		WHERE conversation_id = $1 AND status = 'active'
	`, convID).Scan(&creatorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if creatorID != actorID {
		return ErrForbidden
	}

	members, err := s.getMessagingMembers(ctx, convID, bearerToken)
	if err != nil {
		return err
	}
	if len(members) > 1 {
		return ErrGroupNotEmpty
	}
	if len(members) == 1 {
		if members[0].UserID != actorID || members[0].MemberRole != "owner" {
			return ErrForbidden
		}
		if err := s.leaveMessagingGroup(ctx, convID, actorID, bearerToken); err != nil {
			return err
		}
	}

	_, err = s.db.Exec(ctx, `
		UPDATE groups
		SET status = 'archived', archived_at = NOW(), updated_at = NOW()
		WHERE conversation_id = $1 AND creator_id = $2 AND status = 'active'
	`, convID, actorID)
	return err
}

func (s *Service) reserveQuotaSlot(ctx context.Context, groupID, creatorID uuid.UUID, title string) (time.Time, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return time.Time{}, err
	}
	defer tx.Rollback(ctx)

	// Serialize concurrent group creations by the same user on their users row.
	var userStatus string
	err = tx.QueryRow(ctx, `
		SELECT status FROM users WHERE user_id = $1 FOR UPDATE
	`, creatorID).Scan(&userStatus)
	if errors.Is(err, pgx.ErrNoRows) || userStatus != "active" {
		return time.Time{}, ErrForbidden
	}
	if err != nil {
		return time.Time{}, err
	}

	if s.maxGroupsPerUser == 0 {
		return time.Time{}, fmt.Errorf("%w: group creation is currently disabled", ErrQuotaExceeded)
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM groups
		WHERE creator_id = $1
		  AND status = 'creating'
		  AND created_at <= NOW() - INTERVAL '5 minutes'
	`, creatorID); err != nil {
		return time.Time{}, err
	}

	var used int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM groups
		WHERE creator_id = $1 AND status IN ('creating', 'active')
	`, creatorID).Scan(&used); err != nil {
		return time.Time{}, err
	}
	if used >= s.maxGroupsPerUser {
		return time.Time{}, fmt.Errorf("%w: maximum %d groups per user", ErrQuotaExceeded, s.maxGroupsPerUser)
	}

	var createdAt time.Time
	if err := tx.QueryRow(ctx, `
		INSERT INTO groups (group_id, creator_id, title, status)
		VALUES ($1, $2, $3, 'creating')
		RETURNING created_at
	`, groupID, creatorID, title).Scan(&createdAt); err != nil {
		return time.Time{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return time.Time{}, err
	}
	return createdAt, nil
}

func (s *Service) releaseReservation(groupID uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTxTimeout)
	defer cancel()
	_, _ = s.db.Exec(ctx, `DELETE FROM groups WHERE group_id = $1 AND status = 'creating'`, groupID)
}

func (s *Service) validateInvitedMembers(ctx context.Context, creatorID uuid.UUID, memberIDs []uuid.UUID) error {
	if len(memberIDs) == 0 {
		return nil
	}

	var activeCount int
	if err := s.db.QueryRow(ctx, `
		SELECT COUNT(*)::int FROM users
		WHERE user_id = ANY($1) AND status = 'active'
	`, memberIDs).Scan(&activeCount); err != nil {
		return err
	}
	if activeCount != len(memberIDs) {
		return fmt.Errorf("%w: one or more invited users do not exist or are inactive", ErrInvalidInput)
	}

	var blockedExists bool
	if err := s.db.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM user_blocks
			WHERE (blocker_id = $1 AND blocked_id = ANY($2))
			   OR (blocker_id = ANY($2) AND blocked_id = $1)
		)
	`, creatorID, memberIDs).Scan(&blockedExists); err != nil {
		return err
	}
	if blockedExists {
		return fmt.Errorf("%w: cannot invite blocked users to a group", ErrForbidden)
	}
	return nil
}

func (s *Service) createMessagingGroup(
	ctx context.Context,
	creatorID uuid.UUID,
	bearerToken string,
	title string,
	memberIDs []uuid.UUID,
) (uuid.UUID, error) {
	body, err := json.Marshal(map[string]any{
		"title":      title,
		"member_ids": memberIDs,
	})
	if err != nil {
		return uuid.Nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.messagingEndpoint+"/api/v1/conversations/groups", bytes.NewReader(body))
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: %w", ErrMessagingUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearerToken))
	req.Header.Set("X-App-Key", appKeyZuno)

	if s.authzSigner != nil {
		if minted, signErr := s.authzSigner.SignGroupCreate(creatorID); signErr != nil {
			return uuid.Nil, signErr
		} else if minted != nil && minted.Token != "" {
			req.Header.Set("X-App-Authz", minted.Token)
		}
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: %w", ErrMessagingUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusForbidden {
		return uuid.Nil, ErrForbidden
	}
	if resp.StatusCode == http.StatusUnprocessableEntity {
		return uuid.Nil, ErrMemberLimitExceeded
	}
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return uuid.Nil, fmt.Errorf("%w: status %d: %s", ErrMessagingUnavailable, resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var parsed struct {
		ConversationID uuid.UUID `json:"conversation_id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxUpstreamBytes)).Decode(&parsed); err != nil || parsed.ConversationID == uuid.Nil {
		return uuid.Nil, fmt.Errorf("%w: invalid response from mgl-messaging", ErrMessagingUnavailable)
	}
	return parsed.ConversationID, nil
}

type messagingMember struct {
	UserID     uuid.UUID `json:"user_id"`
	MemberRole string    `json:"member_role"`
}

func (s *Service) getMessagingMembers(ctx context.Context, convID uuid.UUID, bearerToken string) ([]messagingMember, error) {
	path := fmt.Sprintf("%s/api/v1/conversations/%s/members", s.messagingEndpoint, convID.String())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMessagingUnavailable, err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearerToken))
	req.Header.Set("X-App-Key", appKeyZuno)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMessagingUnavailable, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		var parsed struct {
			Items []messagingMember `json:"items"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxUpstreamBytes)).Decode(&parsed); err != nil {
			return nil, fmt.Errorf("%w: decode members: %w", ErrMessagingUnavailable, err)
		}
		return parsed.Items, nil
	case http.StatusNotFound:
		return nil, ErrNotFound
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, ErrForbidden
	default:
		return nil, fmt.Errorf("%w: members status %d", ErrMessagingUnavailable, resp.StatusCode)
	}
}

func (s *Service) leaveMessagingGroup(ctx context.Context, convID, actorID uuid.UUID, bearerToken string) error {
	path := fmt.Sprintf("%s/api/v1/conversations/%s/members/%s", s.messagingEndpoint, convID.String(), actorID.String())
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrMessagingUnavailable, err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearerToken))
	req.Header.Set("X-App-Key", appKeyZuno)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrMessagingUnavailable, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusConflict:
		return ErrGroupNotEmpty
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("%w: leave status %d", ErrMessagingUnavailable, resp.StatusCode)
	}
}

func computeQuota(maxGroups, used int) *Quota {
	if maxGroups < 0 {
		maxGroups = 0
	}
	if used < 0 {
		used = 0
	}
	rem := maxGroups - used
	if rem < 0 {
		rem = 0
	}
	return &Quota{
		MaxGroups: maxGroups,
		Used:      used,
		Remaining: rem,
		CanCreate: rem > 0,
	}
}
