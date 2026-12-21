package messagingauthz

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSignHS256MatchesMessagingVerifierContract(t *testing.T) {
	t.Parallel()

	secret := "test-zuno-dm-secret-32-bytes-long"
	svc := NewService(nil, "", secret, 5*time.Minute)
	uid := uuid.New()
	cid := uuid.New()

	res, err := svc.sign(uid, []string{"direct.send"}, cid, uuid.Nil)
	if err != nil {
		t.Fatalf("sign failed: %v", err)
	}

	parts := strings.Split(res.Token, ".")
	if len(parts) != 3 {
		t.Fatalf("expected 3 JWT segments, got %d", len(parts))
	}

	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	wantSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if parts[2] != wantSig {
		t.Fatalf("signature mismatch")
	}

	rawClaims, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode claims: %v", err)
	}
	var claims struct {
		Iss string   `json:"iss"`
		Sub string   `json:"sub"`
		Aud []string `json:"aud"`
		Act []string `json:"act"`
		CID string   `json:"cid"`
	}
	if err := json.Unmarshal(rawClaims, &claims); err != nil {
		t.Fatalf("unmarshal claims: %v", err)
	}
	if claims.Iss != "zuno" || claims.Sub != uid.String() || claims.CID != cid.String() ||
		len(claims.Aud) != 1 || claims.Aud[0] != "mgl-messaging" ||
		len(claims.Act) != 1 || claims.Act[0] != "direct.send" {
		t.Fatalf("unexpected JWT claims: %+v", claims)
	}
}

func TestFetchDirectPeerFromMessaging_RejectsNonDirect(t *testing.T) {
	t.Parallel()

	actorID := uuid.New()
	peerID := uuid.New()
	directConvID := uuid.New()
	channelConvID := uuid.New()

	mockMsg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-App-Key") != "zuno" || r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/conversations/" + directConvID.String():
			_ = json.NewEncoder(w).Encode(map[string]any{"conversation_type": "direct"})
		case "/api/v1/conversations/" + directConvID.String() + "/members":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"user_id": actorID}, {"user_id": peerID}},
			})
		case "/api/v1/conversations/" + channelConvID.String():
			_ = json.NewEncoder(w).Encode(map[string]any{"conversation_type": "channel"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockMsg.Close()

	svc := NewService(nil, mockMsg.URL, "secret-123", 5*time.Minute)

	gotPeer, err := svc.fetchDirectPeerFromMessaging(context.Background(), actorID, directConvID, "tok")
	if err != nil || gotPeer != peerID {
		t.Fatalf("expected peer %s, got %s err=%v", peerID, gotPeer, err)
	}

	if _, err := svc.fetchDirectPeerFromMessaging(context.Background(), actorID, channelConvID, "tok"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-direct conversation, got %v", err)
	}
}
