-- Authoritative direct-conversation participant index for DM block/privacy enforcement
CREATE TABLE IF NOT EXISTS dm_conversations (
    conversation_id UUID PRIMARY KEY,
    user_low        UUID NOT NULL REFERENCES users(user_id),
    user_high       UUID NOT NULL REFERENCES users(user_id),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (user_low < user_high)
);

CREATE INDEX IF NOT EXISTS idx_dm_conversations_users
    ON dm_conversations (user_low, user_high);
