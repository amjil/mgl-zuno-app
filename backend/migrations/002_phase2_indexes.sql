-- Accelerate user block list pagination
CREATE INDEX IF NOT EXISTS idx_user_blocks_blocker_created
    ON user_blocks (blocker_id, created_at DESC);

-- Accelerate repost lookups & counts per post
CREATE INDEX IF NOT EXISTS idx_post_reposts_post_created
    ON post_reposts (post_id, created_at DESC);

-- Accelerate trending hashtags fallback ordering
CREATE INDEX IF NOT EXISTS idx_hashtags_trending
    ON hashtags (post_count DESC, created_at DESC);

-- Accelerate recent public post joins for trending hashtags
CREATE INDEX IF NOT EXISTS idx_posts_recent_public
    ON posts (created_at DESC)
    WHERE deleted_at IS NULL AND visibility = 'public';
