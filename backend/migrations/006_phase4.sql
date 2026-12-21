-- Post bookmarks (private per user)
CREATE TABLE IF NOT EXISTS post_bookmarks (
    user_id    UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    post_id    UUID NOT NULL REFERENCES posts(post_id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, post_id)
);

CREATE INDEX IF NOT EXISTS idx_post_bookmarks_user_created
    ON post_bookmarks (user_id, created_at DESC, post_id DESC);

-- Accelerate muted-user management list pagination
CREATE INDEX IF NOT EXISTS idx_user_mutes_muter_created
    ON user_mutes (muter_id, created_at DESC, muted_id DESC);

-- Accelerate suggested-users ranking & popular explore window
CREATE INDEX IF NOT EXISTS idx_users_suggested
    ON users (follower_count DESC, created_at DESC)
    WHERE status = 'active';

CREATE INDEX IF NOT EXISTS idx_posts_explore_popular
    ON posts ((like_count + repost_count * 2 + reply_count * 2) DESC, created_at DESC, post_id DESC)
    WHERE deleted_at IS NULL AND visibility = 'public' AND reply_to_post_id IS NULL;
