package events

import (
	"context"
	"fmt"
	"log/slog"

	busclient "github.com/amjil/mgl-event-bus/pkg/client"
	"github.com/amjil/mgl-event-bus/pkg/consumer"
	"github.com/amjil/mgl-event-bus/pkg/event"
	"github.com/amjil/mgl-event-bus/pkg/idempotency"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	identityConsumerName = "zuno_identity_sync"
	storageConsumerName  = "zuno_storage_deleted"
)

type TokenInvalidator interface {
	InvalidateUser(userID uuid.UUID)
}

func RegisterConsumers(
	ctx context.Context,
	bus *busclient.Client,
	pool *pgxpool.Pool,
	invalidator TokenInvalidator,
	logger *slog.Logger,
) error {
	idemStore := idempotency.NewStore(pool)

	// 1. MGL_IDENTITY sync
	identityHandler := idempotency.NewTransactionalHandler(
		idemStore,
		identityConsumerName,
		logger,
		func(ctx context.Context, tx pgx.Tx, evt event.Event) error {
			var payload struct {
				UserID uuid.UUID `json:"user_id"`
			}
			if err := evt.UnmarshalData(&payload); err != nil {
				return fmt.Errorf("%w: unmarshal identity event: %v", consumer.ErrPermanent, err)
			}
			if payload.UserID == uuid.Nil {
				return fmt.Errorf("%w: missing user_id", consumer.ErrPermanent)
			}

			switch evt.Type {
			case "mgl.identity.user.disabled", "mgl.identity.user.deleted":
				status := "disabled"
				if evt.Type == "mgl.identity.user.deleted" {
					status = "deleted"
				}
				if _, err := tx.Exec(ctx, `
					UPDATE users SET status = $2, updated_at = NOW() WHERE user_id = $1
				`, payload.UserID, status); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id = $1`, payload.UserID); err != nil {
					return err
				}
				if invalidator != nil {
					invalidator.InvalidateUser(payload.UserID)
				}

			case "mgl.identity.session.revoked":
				if _, err := tx.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id = $1`, payload.UserID); err != nil {
					return err
				}
				if invalidator != nil {
					invalidator.InvalidateUser(payload.UserID)
				}
			}
			return nil
		},
	)

	if _, err := bus.SubscribeDurable(ctx, consumer.Config{
		Stream:      "MGL_IDENTITY",
		DurableName: identityConsumerName,
		FilterSubjects: []string{
			"mgl.identity.user.disabled",
			"mgl.identity.user.deleted",
			"mgl.identity.session.revoked",
		},
		Concurrency: 2,
	}, identityHandler); err != nil {
		return err
	}

	// 2. MGL_STORAGE object deletion sync
	storageHandler := idempotency.NewTransactionalHandler(
		idemStore,
		storageConsumerName,
		logger,
		func(ctx context.Context, tx pgx.Tx, evt event.Event) error {
			var payload struct {
				ResourceType string    `json:"resource_type"`
				ObjectID     uuid.UUID `json:"object_id"`
			}
			if err := evt.UnmarshalData(&payload); err != nil {
				return fmt.Errorf("%w: unmarshal storage deleted payload: %v", consumer.ErrPermanent, err)
			}
			if payload.ObjectID == uuid.Nil {
				return fmt.Errorf("%w: missing object_id", consumer.ErrPermanent)
			}

			if _, err := tx.Exec(ctx, `
				UPDATE post_media
				SET metadata = COALESCE(metadata, '{}'::jsonb) || '{"unavailable":true}'::jsonb
				WHERE file_id = $1
			`, payload.ObjectID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE users
				SET avatar_file_id = CASE WHEN avatar_file_id = $1 THEN NULL ELSE avatar_file_id END,
				    cover_file_id  = CASE WHEN cover_file_id = $1  THEN NULL ELSE cover_file_id  END,
				    updated_at = NOW()
				WHERE avatar_file_id = $1 OR cover_file_id = $1
			`, payload.ObjectID); err != nil {
				return err
			}
			return nil
		},
	)

	_, err := bus.SubscribeDurable(ctx, consumer.Config{
		Stream:         "MGL_STORAGE",
		DurableName:    storageConsumerName,
		FilterSubjects: []string{"mgl.storage.object.deleted"},
		Concurrency:    2,
	}, storageHandler)
	return err
}
