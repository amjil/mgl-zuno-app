package messagingauthz

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	issuer           = "zuno"
	audience         = "mgl-messaging"
	maxUpstreamBytes = 128 << 10
)

var (
	ErrDisabled     = errors.New("messaging authorization is not configured")
	ErrInvalidInput = errors.New("invalid input")
	ErrForbidden    = errors.New("direct messaging is not allowed between these users")
	ErrNotFound     = errors.New("target user or conversation not found")
)

type MintInput struct {
	Action         string     `json:"action"` // "direct.create" | "direct.send" | "message.send"
	TargetUserID   *uuid.UUID `json:"target_user_id,omitempty"`
	ConversationID *uuid.UUID `json:"conversation_id,omitempty"`
}

type MintResult struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Service struct {
	db                *pgxpool.Pool
	messagingEndpoint string
	secret            []byte
	ttl               time.Duration
	httpClient        *http.Client
}

func NewService(db *pgxpool.Pool, messagingEndpoint, secret string, ttl time.Duration) *Service {
	if ttl <= 0 || ttl > 15*time.Minute {
		ttl = 5 * time.Minute
	}
	return &Service{
		db:                db,
		messagingEndpoint: strings.TrimRight(strings.TrimSpace(messagingEndpoint), "/"),
		secret:            []byte(strings.TrimSpace(secret)),
		ttl:               ttl,
		httpClient:        &http.Client{Timeout: 4 * time.Second},
	}
}

func (s *Service) Enabled() bool {
	return s != nil && len(s.secret) > 0
}

// Mint validates Zuno's social DM policy (active account, no mutual blocks, private-account check)
// and returns a short-lived HS256 X-App-Authz token verifiable by mgl-messaging.
func (s *Service) Mint(ctx context.Context, actorID uuid.UUID, bearerToken string, in MintInput) (*MintResult, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}

	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "message.send" {
		action = "direct.send"
	}

	switch action {
	case "direct.create":
		if in.TargetUserID == nil || *in.TargetUserID == uuid.Nil || *in.TargetUserID == actorID {
			return nil, fmt.Errorf("%w: valid target_user_id is required", ErrInvalidInput)
		}
		if err := s.checkDMAllowed(ctx, actorID, *in.TargetUserID); err != nil {
			return nil, err
		}
		return s.sign(actorID, []string{"direct.create"}, uuid.Nil, *in.TargetUserID)

	case "direct.send":
		if in.ConversationID == nil || *in.ConversationID == uuid.Nil {
			return nil, fmt.Errorf("%w: conversation_id is required", ErrInvalidInput)
		}
		// Never trust client-supplied target_user_id; always resolve the real peer authoritatively.
		peerID, err := s.resolveDirectPeer(ctx, actorID, *in.ConversationID, bearerToken)
		if err != nil {
			return nil, err
		}
		if err := s.checkDMAllowed(ctx, actorID, peerID); err != nil {
			return nil, err
		}
		return s.sign(actorID, []string{"direct.send"}, *in.ConversationID, uuid.Nil)

	default:
		return nil, fmt.Errorf("%w: unsupported action %q", ErrInvalidInput, in.Action)
	}
}

func (s *Service) resolveDirectPeer(ctx context.Context, actorID, convID uuid.UUID, bearerToken string) (uuid.UUID, error) {
	if s.db != nil {
		var userLow, userHigh uuid.UUID
		err := s.db.QueryRow(ctx, `
			SELECT user_low, user_high
			FROM dm_conversations
			WHERE conversation_id = $1
		`, convID).Scan(&userLow, &userHigh)
		if err == nil {
			switch actorID {
			case userLow:
				return userHigh, nil
			case userHigh:
				return userLow, nil
			default:
				return uuid.Nil, ErrForbidden
			}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, err
		}
	}

	if s.messagingEndpoint == "" || strings.TrimSpace(bearerToken) == "" {
		return uuid.Nil, ErrForbidden
	}

	peerID, err := s.fetchDirectPeerFromMessaging(ctx, actorID, convID, bearerToken)
	if err != nil {
		return uuid.Nil, err
	}

	if s.db != nil {
		low, high := orderUUIDs(actorID, peerID)
		_, _ = s.db.Exec(ctx, `
			INSERT INTO dm_conversations (conversation_id, user_low, user_high)
			VALUES ($1, $2, $3)
			ON CONFLICT (conversation_id) DO NOTHING
		`, convID, low, high)
	}
	return peerID, nil
}

func (s *Service) fetchDirectPeerFromMessaging(ctx context.Context, actorID, convID uuid.UUID, bearerToken string) (uuid.UUID, error) {
	// 1. Confirm conversation is a direct conversation accessible by actorID.
	var conv struct {
		ConversationType string `json:"conversation_type"`
	}
	if err := s.getMessagingJSON(ctx, "/api/v1/conversations/"+convID.String(), bearerToken, &conv); err != nil {
		return uuid.Nil, err
	}
	if conv.ConversationType != "direct" {
		return uuid.Nil, ErrForbidden
	}

	// 2. Fetch active members and identify the single peer user.
	var members struct {
		Items []struct {
			UserID uuid.UUID `json:"user_id"`
		} `json:"items"`
	}
	if err := s.getMessagingJSON(ctx, "/api/v1/conversations/"+convID.String()+"/members", bearerToken, &members); err != nil {
		return uuid.Nil, err
	}

	var (
		hasActor bool
		peerID   uuid.UUID
	)
	for _, m := range members.Items {
		if m.UserID == uuid.Nil {
			continue
		}
		if m.UserID == actorID {
			hasActor = true
			continue
		}
		if peerID != uuid.Nil && peerID != m.UserID {
			return uuid.Nil, ErrForbidden
		}
		peerID = m.UserID
	}
	if !hasActor || peerID == uuid.Nil {
		return uuid.Nil, ErrForbidden
	}
	return peerID, nil
}

func (s *Service) getMessagingJSON(ctx context.Context, path, bearerToken string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.messagingEndpoint+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearerToken))
	req.Header.Set("X-App-Key", issuer)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrForbidden
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("mgl-messaging %s returned status %d", path, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxUpstreamBytes)).Decode(dst)
}

func (s *Service) checkDMAllowed(ctx context.Context, actorID, targetUserID uuid.UUID) error {
	var (
		status    string
		isPrivate bool
	)
	err := s.db.QueryRow(ctx, `
		SELECT status, is_private FROM users WHERE user_id = $1
	`, targetUserID).Scan(&status, &isPrivate)
	if errors.Is(err, pgx.ErrNoRows) || status != "active" {
		return ErrNotFound
	}
	if err != nil {
		return err
	}

	var blocked bool
	if err := s.db.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM user_blocks
			WHERE (blocker_id = $1 AND blocked_id = $2)
			   OR (blocker_id = $2 AND blocked_id = $1)
		)
	`, actorID, targetUserID).Scan(&blocked); err != nil {
		return err
	}
	if blocked {
		return ErrForbidden
	}

	// Private accounts only accept DMs from users they follow.
	if isPrivate {
		var targetFollowsActor bool
		if err := s.db.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM follows
				WHERE follower_id = $1 AND following_id = $2
			)
		`, targetUserID, actorID).Scan(&targetFollowsActor); err != nil {
			return err
		}
		if !targetFollowsActor {
			return ErrForbidden
		}
	}
	return nil
}

func (s *Service) sign(userID uuid.UUID, actions []string, convID, targetUserID uuid.UUID) (*MintResult, error) {
	now := time.Now().UTC()
	exp := now.Add(s.ttl)

	headerB64 := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	claims := map[string]any{
		"iss": issuer,
		"sub": userID.String(),
		"aud": []string{audience},
		"iat": now.Unix(),
		"exp": exp.Unix(),
		"act": actions,
	}
	if convID != uuid.Nil {
		claims["cid"] = convID.String()
	}
	if targetUserID != uuid.Nil {
		claims["tid"] = targetUserID.String()
	}

	payloadRaw, err := json.Marshal(claims)
	if err != nil {
		return nil, err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadRaw)
	signingInput := headerB64 + "." + payloadB64

	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte(signingInput))
	sigB64 := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	return &MintResult{
		Token:     signingInput + "." + sigB64,
		ExpiresAt: exp,
	}, nil
}

// SignGroupCreate mints a short-lived group.create authorization token for mgl-messaging.
func (s *Service) SignGroupCreate(userID uuid.UUID) (*MintResult, error) {
	if !s.Enabled() {
		return nil, nil
	}
	return s.sign(userID, []string{"group.create"}, uuid.Nil, uuid.Nil)
}

func orderUUIDs(a, b uuid.UUID) (uuid.UUID, uuid.UUID) {
	if a.String() < b.String() {
		return a, b
	}
	return b, a
}
