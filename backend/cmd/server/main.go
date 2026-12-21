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

	"github.com/jackc/pgx/v5/pgxpool"

	"mgl-zuno-app/internal/auth"
	"mgl-zuno-app/internal/config"
	"mgl-zuno-app/internal/httpapi"
	"mgl-zuno-app/internal/post"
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
	})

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

	userSvc := user.NewService(pool, storageCli)
	socialSvc := social.NewService(pool, storageCli, verifier)
	postSvc := post.NewService(pool, storageCli)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		oauthH.RunCleanup(ctx, 6*time.Hour, logger)
	}()

	router := httpapi.NewRouter(pool, oauthH, verifier, userSvc, socialSvc, postSvc, cfg.AllowedOrigins)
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
}
