package messagingauthz

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSignHS256MatchesMessagingVerifierContract(t *testing.T) {
	t.Parallel()

	secret := "test-zuno-dm-secret-32-bytes-long"
	svc := NewService(nil, secret, 5*time.Minute)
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

	// Verify HMAC-SHA256 signature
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
