package messagingauthz

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	issuer   = "zuno"
	audience = "mgl-messaging"
)

var (
	ErrDisabled     = errors.New("messaging authorization is not configured")
	ErrInvalidInput = errors.New("invalid input")
	ErrForbidden    = errors.New("direct messaging is not allowed between these users")
	ErrNotFound     = errors.New("target user not found")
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
	db     *pgxpool.Pool
	secret []byte
	ttl    time.Duration
}

func NewService(db *pgxpool.Pool, secret string, ttl time.Duration) *Service {
	if ttl <= 0 || ttl > 15*time.Minute {
		ttl = 5 * time.Minute
	}
	return &Service{
		db:     db,
		secret: []byte(strings.TrimSpace(secret)),
		ttl:    ttl,
	}
}

func (s *Service) Enabled() bool {
	return s != nil && len(s.secret) > 0
}

// Mint validates Zuno's social DM policy (active account, no mutual blocks, private-account check)
// and returns a short-lived HS256 X-App-Authz token verifiable by mgl-messaging.
func (s *Service) Mint(ctx context.Context, actorID uuid.UUID, in MintInput) (*MintResult, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}

	action := strings.ToLower(strings.TrimSpace(in.Action))
	// Map MessagingClient's generic "message.send" hint onto mgl-messaging's "direct.send" claim.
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
		if in.TargetUserID != nil && *in.TargetUserID != uuid.Nil {
			if *in.TargetUserID == actorID {
				return nil, fmt.Errorf("%w: cannot message yourself", ErrInvalidInput)
			}
			if err := s.checkDMAllowed(ctx, actorID, *in.TargetUserID); err != nil {
				return nil, err
			}
		}
		return s.sign(actorID, []string{"direct.send"}, *in.ConversationID, uuid.Nil)

	default:
		return nil, fmt.Errorf("%w: unsupported action %q", ErrInvalidInput, in.Action)
	}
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
