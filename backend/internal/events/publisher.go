package events

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	busevent "github.com/amjil/mgl-event-bus/pkg/event"
	"github.com/amjil/mgl-event-bus/pkg/outbox"
	"github.com/google/uuid"
)

const (
	ServiceName = "zuno"

	SubjectUserCreated      = "mgl.zuno.user.created"
	SubjectPostCreated      = "mgl.zuno.post.created"
	SubjectPostDeleted      = "mgl.zuno.post.deleted"
	SubjectSocialFollowed   = "mgl.zuno.social.followed"
	SubjectSocialUnfollowed = "mgl.zuno.social.unfollowed"
	SubjectSocialLiked      = "mgl.zuno.social.liked"
	SubjectSocialReposted   = "mgl.zuno.social.reposted"
	SubjectSocialMentioned  = "mgl.zuno.social.mentioned"

	SubjectNotificationDispatch = "mgl.notification.dispatch"
)

type Notifier interface {
	Notify()
}

type NotificationTarget struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type NotificationDispatch struct {
	AppID            string              `json:"app_id"`
	NotificationType string              `json:"notification_type"`
	RecipientUserIDs []uuid.UUID         `json:"recipient_user_ids"`
	ScopeKey         string              `json:"scope_key,omitempty"`
	ActorID          *uuid.UUID          `json:"actor_id,omitempty"`
	Target           *NotificationTarget `json:"target,omitempty"`
	Title            string              `json:"title"`
	Body             string              `json:"body,omitempty"`
	DeepLink         string              `json:"deep_link,omitempty"`
	Metadata         map[string]any      `json:"metadata,omitempty"`
	DedupKey         string              `json:"dedup_key,omitempty"`
	Priority         string              `json:"priority,omitempty"`
}

type Publisher struct {
	store         *outbox.Store
	notifier      Notifier
	notifEndpoint string
	notifToken    string
	httpClient    *http.Client
	logger        *slog.Logger
}

func NewPublisher(
	store *outbox.Store,
	notifier Notifier,
	notifEndpoint string,
	notifToken string,
	logger *slog.Logger,
) *Publisher {
	return &Publisher{
		store:         store,
		notifier:      notifier,
		notifEndpoint: strings.TrimRight(strings.TrimSpace(notifEndpoint), "/"),
		notifToken:    strings.TrimSpace(notifToken),
		httpClient:    &http.Client{Timeout: 3 * time.Second},
		logger:        logger,
	}
}

// Enqueue writes a standard mgl-event-bus envelope into outbox_events within tx.
// When EVENT_BUS_ENABLED=false (store == nil), this is a safe no-op.
func (p *Publisher) Enqueue(ctx context.Context, tx outbox.DBTX, subject string, data any) error {
	if p == nil || p.store == nil {
		return nil
	}
	evt, err := busevent.New(subject, ServiceName, 1, data)
	if err != nil {
		return err
	}
	return p.store.Insert(ctx, tx, evt)
}

// EnqueueNotification writes a notification dispatch into outbox_events when event bus is enabled.
// Returns true if queued transactionally; when false, caller should invoke DispatchNotificationHTTP after commit.
func (p *Publisher) EnqueueNotification(ctx context.Context, tx outbox.DBTX, req NotificationDispatch) (bool, error) {
	if p == nil || len(req.RecipientUserIDs) == 0 {
		return false, nil
	}
	req.AppID = ServiceName
	if p.store != nil {
		return true, p.Enqueue(ctx, tx, SubjectNotificationDispatch, req)
	}
	return false, nil
}

// Notify wakes the outbox relay worker immediately after tx.Commit succeeds.
func (p *Publisher) Notify() {
	if p != nil && p.notifier != nil {
		p.notifier.Notify()
	}
}

// DispatchNotificationHTTP delivers a notification over HTTP when EVENT_BUS_ENABLED=false.
// Runs best-effort with a short detached timeout so social actions never fail on notification hiccups.
func (p *Publisher) DispatchNotificationHTTP(req NotificationDispatch) {
	if p == nil || p.store != nil || p.notifEndpoint == "" || p.notifToken == "" || len(req.RecipientUserIDs) == 0 {
		return
	}
	req.AppID = ServiceName
	raw, err := json.Marshal(req)
	if err != nil {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		httpReq, err := http.NewRequestWithContext(
			ctx,
			http.MethodPost,
			p.notifEndpoint+"/internal/v1/notifications",
			bytes.NewReader(raw),
		)
		if err != nil {
			return
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("X-Service-Name", ServiceName)
		httpReq.Header.Set("X-Service-Token", p.notifToken)

		resp, err := p.httpClient.Do(httpReq)
		if err != nil {
			if p.logger != nil {
				p.logger.Warn("zuno notification http dispatch failed", "type", req.NotificationType, "error", err)
			}
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 && p.logger != nil {
			p.logger.Warn("zuno notification http dispatch non-2xx", "type", req.NotificationType, "status", resp.StatusCode)
		}
	}()
}

// TruncateExcerpt shortens text cleanly by Unicode runes for notification previews.
func TruncateExcerpt(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func FormatTitle(actorName, actionMongolian string) string {
	name := strings.TrimSpace(actorName)
	if name == "" {
		name = "Zuno"
	}
	return fmt.Sprintf("%s %s", name, actionMongolian)
}
