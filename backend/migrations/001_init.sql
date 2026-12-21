CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- Zuno user profiles (authoritative identity lives in Amjil ID)
CREATE TABLE IF NOT EXISTS users (
    user_id             UUID PRIMARY KEY,
    username            VARCHAR(32) NOT NULL,
    normalized_username VARCHAR(32) NOT NULL UNIQUE,
    display_name        VARCHAR(100) NOT NULL DEFAULT '',
    bio                 TEXT NOT NULL DEFAULT '',
    avatar_file_id      UUID,
    cover_file_id       UUID,
    website             TEXT NOT NULL DEFAULT '',
    location            VARCHAR(255) NOT NULL DEFAULT '',
    is_private          BOOLEAN NOT NULL DEFAULT FALSE,
    status              VARCHAR(20) NOT NULL DEFAULT 'active',
    follower_count      BIGINT NOT NULL DEFAULT 0,
    following_count     BIGINT NOT NULL DEFAULT 0,
    post_count          BIGINT NOT NULL DEFAULT 0,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (status IN ('active', 'disabled', 'deleted')),
    CHECK (follower_count >= 0 AND following_count >= 0 AND post_count >= 0)
);

CREATE INDEX IF NOT EXISTS idx_users_username_trgm
    ON users USING GIN (normalized_username gin_trgm_ops)
    WHERE status = 'active';

CREATE INDEX IF NOT EXISTS idx_users_display_name_trgm
    ON users USING GIN (LOWER(display_name) gin_trgm_ops)
    WHERE status = 'active';

-- BFF OAuth2 sessions storing AES-GCM encrypted mgl-id access/refresh tokens
CREATE TABLE IF NOT EXISTS auth_sessions (
    session_hash       VARCHAR(64) PRIMARY KEY,
    user_id            UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    access_token_enc   TEXT NOT NULL,
    refresh_token_enc  TEXT NOT NULL DEFAULT '',
    access_expires_at  TIMESTAMPTZ NOT NULL,
    session_expires_at TIMESTAMPTZ NOT NULL,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_auth_sessions_user ON auth_sessions (user_id);

-- Posts (regular posts, replies via reply_to_post_id, and quote reposts via quote_post_id)
CREATE TABLE IF NOT EXISTS posts (
    post_id          UUID PRIMARY KEY,
    author_id        UUID NOT NULL REFERENCES users(user_id),
    client_post_id   VARCHAR(128),
    content          TEXT NOT NULL DEFAULT '',
    search_text      TEXT NOT NULL DEFAULT '',
    visibility       VARCHAR(20) NOT NULL DEFAULT 'public',
    reply_to_post_id UUID REFERENCES posts(post_id),
    quote_post_id    UUID REFERENCES posts(post_id),
    reply_count      BIGINT NOT NULL DEFAULT 0,
    like_count       BIGINT NOT NULL DEFAULT 0,
    repost_count     BIGINT NOT NULL DEFAULT 0,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at       TIMESTAMPTZ,
    CHECK (visibility IN ('public', 'followers')),
    CHECK (reply_count >= 0 AND like_count >= 0 AND repost_count >= 0)
);

-- Client Idempotency-Key deduplication per author
CREATE UNIQUE INDEX IF NOT EXISTS uidx_posts_author_client_id
    ON posts (author_id, client_post_id)
    WHERE client_post_id IS NOT NULL;

-- Author profile timeline & following feed keyset pagination
CREATE INDEX IF NOT EXISTS idx_posts_author_created
    ON posts (author_id, created_at DESC, post_id DESC)
    WHERE deleted_at IS NULL;

-- Explore feed keyset pagination (public top-level posts)
CREATE INDEX IF NOT EXISTS idx_posts_explore_public
    ON posts (created_at DESC, post_id DESC)
    WHERE deleted_at IS NULL AND visibility = 'public' AND reply_to_post_id IS NULL;

-- Post replies listing
CREATE INDEX IF NOT EXISTS idx_posts_reply_to
    ON posts (reply_to_post_id, created_at ASC, post_id ASC)
    WHERE deleted_at IS NULL AND reply_to_post_id IS NOT NULL;

-- Partial GIN trigram index for Mongolian/Cyrillic/Latin post search
CREATE INDEX IF NOT EXISTS idx_posts_search_text_trgm
    ON posts USING GIN (search_text gin_trgm_ops)
    WHERE deleted_at IS NULL AND search_text <> '';

-- Image attachments (max 4 per post; files managed by mgl-storage)
CREATE TABLE IF NOT EXISTS post_media (
    id            UUID PRIMARY KEY,
    post_id       UUID NOT NULL REFERENCES posts(post_id) ON DELETE CASCADE,
    owner_id      UUID NOT NULL REFERENCES users(user_id),
    file_id       UUID NOT NULL,
    display_order INTEGER NOT NULL DEFAULT 0,
    alt_text      TEXT NOT NULL DEFAULT '',
    metadata      JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (post_id, display_order),
    CHECK (display_order >= 0 AND display_order < 4)
);

CREATE INDEX IF NOT EXISTS idx_post_media_post ON post_media (post_id, display_order ASC);

-- Unidirectional follow graph
CREATE TABLE IF NOT EXISTS follows (
    follower_id  UUID NOT NULL REFERENCES users(user_id),
    following_id UUID NOT NULL REFERENCES users(user_id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (follower_id, following_id),
    CHECK (follower_id <> following_id)
);

CREATE INDEX IF NOT EXISTS idx_follows_follower_created
    ON follows (follower_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_follows_following_created
    ON follows (following_id, created_at DESC);

-- Idempotent post likes
CREATE TABLE IF NOT EXISTS post_likes (
    user_id    UUID NOT NULL REFERENCES users(user_id),
    post_id    UUID NOT NULL REFERENCES posts(post_id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, post_id)
);

CREATE INDEX IF NOT EXISTS idx_post_likes_post ON post_likes (post_id, created_at DESC);

-- Plain reposts (no duplicate content copy)
CREATE TABLE IF NOT EXISTS post_reposts (
    user_id    UUID NOT NULL REFERENCES users(user_id),
    post_id    UUID NOT NULL REFERENCES posts(post_id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, post_id)
);

CREATE INDEX IF NOT EXISTS idx_post_reposts_user_created
    ON post_reposts (user_id, created_at DESC);

-- Normalized hashtags (handles Mongolian Unicode FVS/MVS folding)
CREATE TABLE IF NOT EXISTS hashtags (
    hashtag_id      UUID PRIMARY KEY,
    name            VARCHAR(255) NOT NULL,
    normalized_name VARCHAR(255) NOT NULL UNIQUE,
    post_count      BIGINT NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (post_count >= 0)
);

CREATE INDEX IF NOT EXISTS idx_hashtags_norm_trgm
    ON hashtags USING GIN (normalized_name gin_trgm_ops);

CREATE TABLE IF NOT EXISTS post_hashtags (
    post_id    UUID NOT NULL REFERENCES posts(post_id) ON DELETE CASCADE,
    hashtag_id UUID NOT NULL REFERENCES hashtags(hashtag_id) ON DELETE CASCADE,
    PRIMARY KEY (post_id, hashtag_id)
);

CREATE INDEX IF NOT EXISTS idx_post_hashtags_tag ON post_hashtags (hashtag_id, post_id);

-- User mentions inside posts
CREATE TABLE IF NOT EXISTS post_mentions (
    post_id           UUID NOT NULL REFERENCES posts(post_id) ON DELETE CASCADE,
    mentioned_user_id UUID NOT NULL REFERENCES users(user_id),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (post_id, mentioned_user_id)
);

CREATE INDEX IF NOT EXISTS idx_post_mentions_user ON post_mentions (mentioned_user_id, created_at DESC);

-- Blocks & mutes
CREATE TABLE IF NOT EXISTS user_blocks (
    blocker_id UUID NOT NULL REFERENCES users(user_id),
    blocked_id UUID NOT NULL REFERENCES users(user_id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (blocker_id, blocked_id),
    CHECK (blocker_id <> blocked_id)
);

CREATE INDEX IF NOT EXISTS idx_user_blocks_blocked ON user_blocks (blocked_id);

CREATE TABLE IF NOT EXISTS user_mutes (
    muter_id   UUID NOT NULL REFERENCES users(user_id),
    muted_id   UUID NOT NULL REFERENCES users(user_id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (muter_id, muted_id),
    CHECK (muter_id <> muted_id)
);

-- Moderation reports
CREATE TABLE IF NOT EXISTS reports (
    report_id   UUID PRIMARY KEY,
    reporter_id UUID NOT NULL REFERENCES users(user_id),
    target_type VARCHAR(20) NOT NULL,
    target_id   UUID NOT NULL,
    reason      VARCHAR(50) NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    status      VARCHAR(20) NOT NULL DEFAULT 'pending',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (target_type IN ('post', 'user', 'media')),
    CHECK (reason IN ('spam', 'harassment', 'misinformation', 'illegal', 'other')),
    CHECK (status IN ('pending', 'reviewed', 'resolved', 'dismissed'))
);

CREATE INDEX IF NOT EXISTS idx_reports_status_created
    ON reports (status, created_at DESC);

-- Standard mgl-event-bus consumer idempotency & transactional outbox tables
CREATE TABLE IF NOT EXISTS consumed_events (
    event_id      VARCHAR(64)  NOT NULL,
    consumer_name VARCHAR(128) NOT NULL,
    consumed_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    PRIMARY KEY (event_id, consumer_name)
);

CREATE INDEX IF NOT EXISTS idx_consumed_events_consumed_at
    ON consumed_events (consumed_at);

CREATE TABLE IF NOT EXISTS outbox_events (
    id              VARCHAR(64)  PRIMARY KEY,
    subject         VARCHAR(255) NOT NULL,
    payload         JSONB        NOT NULL,
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    published_at    TIMESTAMPTZ,
    attempts        INTEGER      NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    last_error      TEXT
);

CREATE INDEX IF NOT EXISTS idx_outbox_events_pending
    ON outbox_events (next_attempt_at ASC, created_at ASC)
    WHERE published_at IS NULL;
