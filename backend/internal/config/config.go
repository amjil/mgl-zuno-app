package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Config struct {
	AppEnv         string
	Addr           string
	DatabaseURL    string
	FrontendURL    string
	AllowedOrigins []string
	SessionSecret  string
	SecureCookie   bool

	// mgl-id OAuth2 / OIDC
	MglIDBaseURL      string
	MglIDPublicURL    string
	MglIDClientID     string
	MglIDClientSecret string
	MglIDRedirectURI  string
	AuthCacheTTL      time.Duration
	AdminUserIDs      []uuid.UUID

	// mgl-storage
	StorageInternalURL  string
	StoragePublicURL    string
	StorageServiceName  string
	StorageServiceToken string
	StorageGrantSecret  string
	StorageGrantTTL     time.Duration

	// mgl-event-bus & mgl-notification
	EventBusEnabled          bool
	EventBusEndpoint         string
	EventBusUser             string
	EventBusPassword         string
	EventBusToken            string
	EventBusTLSCA            string
	NotificationEndpoint     string
	NotificationServiceToken string

	// mgl-messaging DM authorization (HS256 X-App-Authz)
	MessagingEndpoint    string
	MessagingAuthzSecret string
	MessagingAuthzTTL    time.Duration

	// Group chat limits
	MaxGroupsPerUser int
	MaxGroupMembers  int

	// mgl-push
	PushEndpoint     string
	PushServiceName  string
	PushServiceToken string
}

func Load() (Config, error) {
	adminIDs, err := getEnvUUIDList("ZUNO_ADMIN_USER_IDS")
	if err != nil {
		return Config{}, fmt.Errorf("invalid ZUNO_ADMIN_USER_IDS: %w", err)
	}

	mglIDBase := strings.TrimRight(getEnv("MGL_ID_BASE_URL", "http://127.0.0.1:4004"), "/")
	cfg := Config{
		AppEnv:                   getEnv("APP_ENV", "development"),
		Addr:                     getEnv("HTTP_ADDR", ":4006"),
		DatabaseURL:              strings.TrimSpace(os.Getenv("DATABASE_URL")),
		FrontendURL:              strings.TrimRight(getEnv("FRONTEND_URL", "http://127.0.0.1:5174"), "/"),
		AllowedOrigins:           getEnvOriginList("CORS_ALLOWED_ORIGINS", []string{"http://127.0.0.1:5174", "http://localhost:5174"}),
		SessionSecret:            strings.TrimSpace(os.Getenv("SESSION_SECRET")),
		SecureCookie:             getEnvBool("SECURE_COOKIE", false),
		MglIDBaseURL:             mglIDBase,
		MglIDPublicURL:           strings.TrimRight(getEnv("MGL_ID_PUBLIC_URL", mglIDBase), "/"),
		MglIDClientID:            strings.TrimSpace(os.Getenv("MGL_ID_CLIENT_ID")),
		MglIDClientSecret:        strings.TrimSpace(os.Getenv("MGL_ID_CLIENT_SECRET")),
		MglIDRedirectURI:         strings.TrimSpace(os.Getenv("MGL_ID_REDIRECT_URI")),
		AuthCacheTTL:             getEnvDuration("AUTH_INTROSPECT_CACHE_TTL", 30*time.Second),
		AdminUserIDs:             adminIDs,
		StorageInternalURL:       strings.TrimRight(strings.TrimSpace(os.Getenv("MGL_STORAGE_INTERNAL_URL")), "/"),
		StoragePublicURL:         strings.TrimRight(strings.TrimSpace(os.Getenv("MGL_STORAGE_PUBLIC_URL")), "/"),
		StorageServiceName:       getEnv("MGL_STORAGE_SERVICE_NAME", "zuno"),
		StorageServiceToken:      strings.TrimSpace(os.Getenv("MGL_STORAGE_SERVICE_TOKEN")),
		StorageGrantSecret:       strings.TrimSpace(os.Getenv("STORAGE_GRANT_SECRET")),
		StorageGrantTTL:          getEnvDuration("STORAGE_GRANT_TTL", 120*time.Second),
		EventBusEnabled:          getEnvBool("EVENT_BUS_ENABLED", false),
		EventBusEndpoint:         getEnv("MGL_EVENT_BUS_ENDPOINT", "nats://127.0.0.1:4222"),
		EventBusUser:             getEnv("MGL_EVENT_BUS_USER", "zuno"),
		EventBusPassword:         strings.TrimSpace(os.Getenv("MGL_EVENT_BUS_PASSWORD")),
		EventBusToken:            strings.TrimSpace(os.Getenv("MGL_EVENT_BUS_TOKEN")),
		EventBusTLSCA:            strings.TrimSpace(os.Getenv("MGL_EVENT_BUS_TLS_CA")),
		NotificationEndpoint:     strings.TrimRight(strings.TrimSpace(os.Getenv("MGL_NOTIFICATION_ENDPOINT")), "/"),
		NotificationServiceToken: strings.TrimSpace(os.Getenv("MGL_NOTIFICATION_SERVICE_TOKEN")),
		MessagingEndpoint:        strings.TrimRight(getEnv("MGL_MESSAGING_ENDPOINT", "http://127.0.0.1:4003"), "/"),
		MessagingAuthzSecret:     strings.TrimSpace(os.Getenv("MGL_MESSAGING_AUTHZ_SECRET")),
		MessagingAuthzTTL:        getEnvDuration("MGL_MESSAGING_AUTHZ_TTL", 5*time.Minute),
		MaxGroupsPerUser:         getEnvNonNegativeInt("MAX_GROUPS_PER_USER", 0),
		MaxGroupMembers:          getEnvPositiveInt("MAX_GROUP_MEMBERS", 50),
		PushEndpoint:             strings.TrimRight(strings.TrimSpace(os.Getenv("MGL_PUSH_ENDPOINT")), "/"),
		PushServiceName:          getEnv("MGL_PUSH_SERVICE_NAME", "zuno"),
		PushServiceToken:         strings.TrimSpace(os.Getenv("MGL_PUSH_SERVICE_TOKEN")),
	}

	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	if len(cfg.SessionSecret) < 32 {
		return Config{}, fmt.Errorf("SESSION_SECRET must be at least 32 characters")
	}
	if cfg.MglIDClientID == "" || cfg.MglIDClientSecret == "" || cfg.MglIDRedirectURI == "" {
		return Config{}, fmt.Errorf("MGL_ID_CLIENT_ID, MGL_ID_CLIENT_SECRET, and MGL_ID_REDIRECT_URI are required")
	}
	for _, origin := range cfg.AllowedOrigins {
		if origin == "*" {
			return Config{}, fmt.Errorf("CORS_ALLOWED_ORIGINS must not contain '*'")
		}
	}
	return cfg, nil
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return fallback
}

func getEnvOriginList(key string, fallback []string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if t := strings.TrimRight(strings.TrimSpace(p), "/"); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return out
}

func getEnvNonNegativeInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return fallback
}

func getEnvPositiveInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}

func getEnvUUIDList(key string) ([]uuid.UUID, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil, nil
	}
	var out []uuid.UUID
	for _, part := range strings.Split(raw, ",") {
		s := strings.TrimSpace(part)
		if s == "" {
			continue
		}
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("invalid uuid %q: %w", s, err)
		}
		out = append(out, id)
	}
	return out, nil
}
