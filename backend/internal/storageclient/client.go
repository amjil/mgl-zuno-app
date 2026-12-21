package storageclient

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	grantIssuer   = "zuno"
	grantAudience = "mgl-storage"
)

var (
	ErrStorageUnavailable = errors.New("storage service unavailable")
	ErrInvalidAttachment  = errors.New("invalid or unauthorized media object")
)

type VerifiedMeta struct {
	ObjectID uuid.UUID
	Metadata map[string]any
}

type Client interface {
	VerifyImages(ctx context.Context, ownerID uuid.UUID, fileIDs []uuid.UUID) (map[uuid.UUID]VerifiedMeta, error)
	BuildImageURL(fileID uuid.UUID, variant string, viewerID *uuid.UUID, needsGrant bool) string
}

type HTTPClientConfig struct {
	InternalURL  string
	PublicURL    string
	ServiceName  string
	ServiceToken string
	GrantSecret  string
	GrantTTL     time.Duration
	Timeout      time.Duration
}

type HTTPClient struct {
	internalURL  string
	publicURL    string
	serviceName  string
	serviceToken string
	grantSecret  []byte
	grantTTL     time.Duration
	httpClient   *http.Client
}

func NewHTTPClient(cfg HTTPClientConfig) *HTTPClient {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	grantTTL := cfg.GrantTTL
	if grantTTL <= 0 {
		grantTTL = 120 * time.Second
	}
	serviceName := strings.TrimSpace(cfg.ServiceName)
	if serviceName == "" {
		serviceName = "zuno"
	}
	return &HTTPClient{
		internalURL:  strings.TrimRight(strings.TrimSpace(cfg.InternalURL), "/"),
		publicURL:    strings.TrimRight(strings.TrimSpace(cfg.PublicURL), "/"),
		serviceName:  serviceName,
		serviceToken: strings.TrimSpace(cfg.ServiceToken),
		grantSecret:  []byte(strings.TrimSpace(cfg.GrantSecret)),
		grantTTL:     grantTTL,
		httpClient:   &http.Client{Timeout: timeout},
	}
}

// VerifyImages checks via mgl-storage that every fileID exists, belongs to ownerID, and belongs to app "zuno".
func (c *HTTPClient) VerifyImages(ctx context.Context, ownerID uuid.UUID, fileIDs []uuid.UUID) (map[uuid.UUID]VerifiedMeta, error) {
	if len(fileIDs) == 0 {
		return map[uuid.UUID]VerifiedMeta{}, nil
	}
	if c == nil || c.internalURL == "" || c.serviceToken == "" {
		return nil, ErrStorageUnavailable
	}

	items := make([]map[string]any, 0, len(fileIDs))
	for _, id := range fileIDs {
		if id == uuid.Nil {
			return nil, ErrInvalidAttachment
		}
		items = append(items, map[string]any{
			"resource_type": "image",
			"object_id":     id,
		})
	}

	reqBody, err := json.Marshal(map[string]any{
		"owner_id": ownerID,
		"app_name": "zuno",
		"items":    items,
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.internalURL+"/internal/v1/objects/verify", bytes.NewReader(reqBody))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStorageUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Service-Name", c.serviceName)
	req.Header.Set("X-Service-Token", c.serviceToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStorageUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusForbidden {
		return nil, ErrInvalidAttachment
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrStorageUnavailable, resp.StatusCode)
	}

	var parsed struct {
		Items []struct {
			ObjectID uuid.UUID      `json:"object_id"`
			Valid    bool           `json:"valid"`
			Reason   string         `json:"reason"`
			Metadata map[string]any `json:"metadata"`
		} `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128<<10)).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%w: decode verify response: %w", ErrStorageUnavailable, err)
	}

	verified := make(map[uuid.UUID]VerifiedMeta, len(parsed.Items))
	for _, it := range parsed.Items {
		if !it.Valid {
			if it.Reason == "internal_error" {
				return nil, ErrStorageUnavailable
			}
			return nil, fmt.Errorf("%w: %s (%s)", ErrInvalidAttachment, it.ObjectID, it.Reason)
		}
		verified[it.ObjectID] = VerifiedMeta{
			ObjectID: it.ObjectID,
			Metadata: it.Metadata,
		}
	}
	for _, id := range fileIDs {
		if _, ok := verified[id]; !ok {
			return nil, fmt.Errorf("%w: missing verification for %s", ErrInvalidAttachment, id)
		}
	}
	return verified, nil
}

// BuildImageURL builds a display URL for an image stored in mgl-storage.
// Private or followers-only images receive a short-lived HMAC grant token when configured.
func (c *HTTPClient) BuildImageURL(fileID uuid.UUID, variant string, viewerID *uuid.UUID, needsGrant bool) string {
	if c == nil || c.publicURL == "" || fileID == uuid.Nil {
		return ""
	}
	if variant != "thumbnail" {
		variant = "medium"
	}
	base := fmt.Sprintf("%s/api/v1/images/%s/%s", c.publicURL, fileID.String(), variant)
	if !needsGrant || len(c.grantSecret) == 0 || viewerID == nil || *viewerID == uuid.Nil {
		return base
	}
	tok, err := c.signGrant(fileID, *viewerID)
	if err != nil {
		return base
	}
	q := url.Values{}
	q.Set("grant", tok)
	return base + "?" + q.Encode()
}

func (c *HTTPClient) signGrant(objectID, viewerID uuid.UUID) (string, error) {
	raw, err := json.Marshal(map[string]any{
		"iss":      grantIssuer,
		"aud":      grantAudience,
		"res_type": "image",
		"obj_id":   objectID,
		"sub":      viewerID,
		"exp":      time.Now().UTC().Add(c.grantTTL).Unix(),
	})
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, c.grantSecret)
	_, _ = mac.Write([]byte(payloadB64))
	sigB64 := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payloadB64 + "." + sigB64, nil
}
