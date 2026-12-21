-- Authoritative Zuno group registry enforcing per-user configurable creation quotas
CREATE TABLE IF NOT EXISTS groups (
    group_id        UUID PRIMARY KEY,
    conversation_id UUID UNIQUE,
    creator_id      UUID NOT NULL REFERENCES users(user_id),
    title           VARCHAR(100) NOT NULL,
    status          VARCHAR(20) NOT NULL DEFAULT 'creating',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    archived_at     TIMESTAMPTZ,
    CHECK (status IN ('creating', 'active', 'archived'))
);

CREATE INDEX IF NOT EXISTS idx_groups_creator_active
    ON groups (creator_id)
    WHERE status IN ('creating', 'active');
