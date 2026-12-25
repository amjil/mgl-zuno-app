package pushclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	appIDZuno        = "zuno"
	maxResponseBytes = 64 << 10
	vapidCacheTTL    = 5 * time.Minute
)

var (
	ErrUnavailable  = errors.New("push service unavailable")
	ErrInvalidInput = errors.New("invalid push subscription")
	ErrForbidden    = errors.New("forbidden")
	ErrNotFound     = errors.New("subscription not found")
)

type RegisterSubscriptionInput struct {
	Endpoint       string `json:"endpoint"`
	ExpirationTime *int64 `json:"expiration_time,omitempty"`
	P256dh         string `json:"p256dh"`
	Auth           string `json:"auth"`
}

type RegisterResult struct {
	ID     uuid.UUID `json:"id"`
	Status string    `json:"status"`
}

type SubscriptionSummary struct {
	ID             uuid.UUID  `json:"id"`
	AppID          string     `json:"app_id"`
	UserID         string     `json:"user_id"`
	Status         string     `json:"status"`
	ExpirationTime *time.Time `json:"expiration_time,omitempty"`
	LastSuccessAt  *time.Time `json:"last_success_at,omitempty"`
	LastFailureAt  *time.Time `json:"last_failure_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type Client struct {
	endpoint     string
	serviceName  string
	serviceToken string
	httpClient   *http.Client

	mu            sync.RWMutex
	cachedPubKey  string
	cachedEnabled bool
	cacheUntil    time.Time
}

func NewClient(endpoint, serviceName, serviceToken string) *Client {
	name := strings.TrimSpace(serviceName)
	if name == "" {
		name = appIDZuno
	}
	return &Client{
		endpoint:     strings.TrimRight(strings.TrimSpace(endpoint), "/"),
		serviceName:  name,
		serviceToken: strings.TrimSpace(serviceToken),
		httpClient:   &http.Client{Timeout: 5 * time.Second},
	}
}

func (c *Client) Enabled() bool {
	return c != nil && c.endpoint != "" && c.serviceToken != ""
}

// GetVAPIDPublicKey fetches Zuno's VAPID public key from mgl-push with short in-memory caching.
func (c *Client) GetVAPIDPublicKey(ctx context.Context) (string, bool, error) {
	if !c.Enabled() {
		return "", false, nil
	}

	now := time.Now()
	c.mu.RLock()
	if now.Before(c.cacheUntil) {
		key, ok := c.cachedPubKey, c.cachedEnabled
		c.mu.RUnlock()
		return key, ok, nil
	}
	c.mu.RUnlock()

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		c.endpoint+"/api/v1/apps/"+appIDZuno+"/vapid-public-key",
		nil,
	)
	if err != nil {
		return "", false, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden {
		c.setVAPIDCache("", false, now.Add(30*time.Second))
		return "", false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	}

	var parsed struct {
		PublicKey string `json:"public_key"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&parsed); err != nil {
		return "", false, fmt.Errorf("%w: decode vapid key: %w", ErrUnavailable, err)
	}
	key := strings.TrimSpace(parsed.PublicKey)
	enabled := key != ""
	c.setVAPIDCache(key, enabled, now.Add(vapidCacheTTL))
	return key, enabled, nil
}

func (c *Client) setVAPIDCache(key string, enabled bool, until time.Time) {
	c.mu.Lock()
	c.cachedPubKey = key
	c.cachedEnabled = enabled
	c.cacheUntil = until
	c.mu.Unlock()
}

// RegisterSubscription forwards the authenticated user's browser PushSubscription to mgl-push.
func (c *Client) RegisterSubscription(ctx context.Context, userID uuid.UUID, in RegisterSubscriptionInput) (*RegisterResult, error) {
	if !c.Enabled() {
		return nil, ErrUnavailable
	}
	payload := map[string]any{
		"app_id":  appIDZuno,
		"user_id": userID.String(),
		"subscription": map[string]any{
			"endpoint":       strings.TrimSpace(in.Endpoint),
			"expirationTime": in.ExpirationTime,
			"keys": map[string]string{
				"p256dh": strings.TrimSpace(in.P256dh),
				"auth":   strings.TrimSpace(in.Auth),
			},
		},
	}

	var out RegisterResult
	if err := c.doServiceJSON(ctx, http.MethodPost, "/api/v1/subscriptions", payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteSubscriptionByEndpoint deactivates the browser's subscription for userID in mgl-push.
func (c *Client) DeleteSubscriptionByEndpoint(ctx context.Context, userID uuid.UUID, endpoint string) error {
	if !c.Enabled() {
		return nil
	}
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return ErrInvalidInput
	}
	return c.doServiceJSON(ctx, http.MethodDelete, "/api/v1/subscriptions", map[string]any{
		"app_id":   appIDZuno,
		"user_id":  userID.String(),
		"endpoint": endpoint,
	}, nil)
}

// DeleteSubscriptionByID deactivates a specific subscription ID owned by userID.
func (c *Client) DeleteSubscriptionByID(ctx context.Context, userID, subID uuid.UUID) error {
	if !c.Enabled() {
		return nil
	}
	// Verify the subscription belongs to userID before deactivating on mgl-push.
	subs, err := c.ListSubscriptions(ctx, userID)
	if err != nil {
		return err
	}
	owned := false
	for _, s := range subs {
		if s.ID == subID {
			owned = true
			break
		}
	}
	if !owned {
		return ErrNotFound
	}
	return c.doServiceJSON(ctx, http.MethodDelete, "/api/v1/subscriptions/"+subID.String(), nil, nil)
}

func (c *Client) ListSubscriptions(ctx context.Context, userID uuid.UUID) ([]SubscriptionSummary, error) {
	if !c.Enabled() {
		return []SubscriptionSummary{}, nil
	}
	q := url.Values{}
	q.Set("app_id", appIDZuno)
	q.Set("user_id", userID.String())

	var parsed struct {
		Items []SubscriptionSummary `json:"items"`
	}
	if err := c.doServiceJSON(ctx, http.MethodGet, "/api/v1/subscriptions?"+q.Encode(), nil, &parsed); err != nil {
		return nil, err
	}
	if parsed.Items == nil {
		return []SubscriptionSummary{}, nil
	}
	return parsed.Items, nil
}

func (c *Client) doServiceJSON(ctx context.Context, method, path string, body any, dst any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, reader)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Service-Name", c.serviceName)
	req.Header.Set("X-Service-Token", c.serviceToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()

	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		if dst != nil && len(rawResp) > 0 {
			if err := json.Unmarshal(rawResp, dst); err != nil {
				return fmt.Errorf("%w: decode response: %w", ErrUnavailable, err)
			}
		}
		return nil
	case resp.StatusCode == http.StatusBadRequest:
		return fmt.Errorf("%w: %s", ErrInvalidInput, extractUpstreamErr(rawResp))
	case resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrForbidden, extractUpstreamErr(rawResp))
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	}
}

func extractUpstreamErr(raw []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error != "" {
		return e.Error
	}
	return "request rejected"
}
