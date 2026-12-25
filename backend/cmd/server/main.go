package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	busclient "github.com/amjil/mgl-event-bus/pkg/client"
	busconfig "github.com/amjil/mgl-event-bus/pkg/config"
	busoutbox "github.com/amjil/mgl-event-bus/pkg/outbox"
	"github.com/jackc/pgx/v5/pgxpool"

	"mgl-zuno-app/internal/auth"
	"mgl-zuno-app/internal/config"
	"mgl-zuno-app/internal/events"
	"mgl-zuno-app/internal/group"
	"mgl-zuno-app/internal/httpapi"
	"mgl-zuno-app/internal/messagingauthz"
	"mgl-zuno-app/internal/post"
	"mgl-zuno-app/internal/pushclient"
	"mgl-zuno-app/internal/social"
	"mgl-zuno-app/internal/storageclient"
	"mgl-zuno-app/internal/user"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("load config failed", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("connect postgres failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		logger.Error("ping postgres failed", "error", err)
		os.Exit(1)
	}

	verifier := auth.NewVerifier(
		cfg.MglIDBaseURL,
		cfg.MglIDClientID,
		cfg.MglIDClientSecret,
		cfg.AuthCacheTTL,
		cfg.AdminUserIDs,
	)

	var storageCli storageclient.Client
	if cfg.StorageInternalURL != "" || cfg.StoragePublicURL != "" {
		storageCli = storageclient.NewHTTPClient(storageclient.HTTPClientConfig{
			InternalURL:  cfg.StorageInternalURL,
			PublicURL:    cfg.StoragePublicURL,
			ServiceName:  cfg.StorageServiceName,
			ServiceToken: cfg.StorageServiceToken,
			GrantSecret:  cfg.StorageGrantSecret,
			GrantTTL:     cfg.StorageGrantTTL,
		})
	}

	var (
		bus          *busclient.Client
		outboxStore  *busoutbox.Store
		outboxWorker *busoutbox.Worker
		wg           sync.WaitGroup
	)
	if cfg.EventBusEnabled {
		bus, err = busclient.Connect(busconfig.Config{
			ServiceName: events.ServiceName,
			URL:         cfg.EventBusEndpoint,
			Username:    cfg.EventBusUser,
			Password:    cfg.EventBusPassword,
			Token:       cfg.EventBusToken,
			TLSCAFile:   cfg.EventBusTLSCA,
			Logger:      logger,
		})
		if err != nil {
			logger.Error("connect mgl-event-bus failed", "error", err)
			os.Exit(1)
		}

		outboxStore = busoutbox.NewStore(pool)
		outboxWorker, err = busoutbox.NewWorker(pool, bus, busoutbox.WorkerConfig{
			ServiceName: events.ServiceName,
			Logger:      logger,
		})
		if err != nil {
			logger.Error("init outbox worker failed", "error", err)
			os.Exit(1)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = outboxWorker.Run(ctx)
		}()

		if err := events.RegisterConsumers(ctx, bus, pool, verifier, logger); err != nil {
			logger.Error("register event consumers failed", "error", err)
			os.Exit(1)
		}
	}

	var notifier events.Notifier
	if outboxWorker != nil {
		notifier = outboxWorker
	}
	eventPub := events.NewPublisher(outboxStore, notifier, cfg.NotificationEndpoint, cfg.NotificationServiceToken, logger)

	oauthH := auth.NewOAuthHandler(pool, auth.OAuthConfig{
		InternalBaseURL: cfg.MglIDBaseURL,
		PublicBaseURL:   cfg.MglIDPublicURL,
		ClientID:        cfg.MglIDClientID,
		ClientSecret:    cfg.MglIDClientSecret,
		RedirectURI:     cfg.MglIDRedirectURI,
		FrontendURL:     cfg.FrontendURL,
		SessionSecret:   cfg.SessionSecret,
		SecureCookie:    cfg.SecureCookie,
		AdminUserIDs:    cfg.AdminUserIDs,
		AdminChecker: func(ctx context.Context, accessToken string) bool {
			_, isAdmin, err := verifier.VerifyToken(ctx, accessToken)
			return err == nil && isAdmin
		},
		Storage:   storageCli,
		Publisher: eventPub,
	})

	msgAuthz := messagingauthz.NewService(pool, cfg.MessagingEndpoint, cfg.MessagingAuthzSecret, cfg.MessagingAuthzTTL)

	userSvc := user.NewService(pool, storageCli)
	socialSvc := social.NewService(pool, storageCli, verifier, eventPub)
	postSvc := post.NewService(pool, storageCli, eventPub)
	groupSvc := group.NewService(
		pool,
		cfg.MessagingEndpoint,
		msgAuthz,
		cfg.MaxGroupsPerUser,
		cfg.MaxGroupMembers,
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		oauthH.RunCleanup(ctx, 6*time.Hour, logger)
	}()

	var pushCli *pushclient.Client
	if cfg.PushEndpoint != "" && cfg.PushServiceToken != "" {
		pushCli = pushclient.NewClient(cfg.PushEndpoint, cfg.PushServiceName, cfg.PushServiceToken)
	}

	router := httpapi.NewRouter(pool, oauthH, verifier, userSvc, socialSvc, postSvc, msgAuthz, groupSvc, pushCli, cfg.AllowedOrigins)
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		logger.Info("zuno server started", "addr", cfg.Addr, "env", cfg.AppEnv)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("http server error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	wg.Wait()
	if bus != nil {
		_ = bus.Close(shutdownCtx)
	}
}
