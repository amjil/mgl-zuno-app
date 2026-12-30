-- Two-level flattened nested-reply index columns
-- root_post_id: owning top-level post ID (NULL on the top-level post itself)
-- root_reply_id: owning first-level comment ID (NULL on top-level posts and first-level comments; second-level and deeper point to the owning first-level comment)
ALTER TABLE posts
    ADD COLUMN IF NOT EXISTS root_post_id UUID REFERENCES posts(post_id),
    ADD COLUMN IF NOT EXISTS root_reply_id UUID REFERENCES posts(post_id);

CREATE INDEX IF NOT EXISTS idx_posts_root_reply
    ON posts (root_reply_id, created_at ASC, post_id ASC)
    WHERE deleted_at IS NULL AND root_reply_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_posts_root_post
    ON posts (root_post_id)
    WHERE deleted_at IS NULL AND root_post_id IS NOT NULL;

-- Idempotently backfill thread ownership for existing replies
WITH RECURSIVE chain AS (
    SELECT
        p.post_id,
        p.reply_to_post_id AS root_post_id,
        NULL::uuid AS root_reply_id,
        p.post_id AS level1_id
    FROM posts p
    JOIN posts parent ON parent.post_id = p.reply_to_post_id
    WHERE p.reply_to_post_id IS NOT NULL
      AND parent.reply_to_post_id IS NULL

    UNION ALL

    SELECT
        child.post_id,
        c.root_post_id,
        c.level1_id AS root_reply_id,
        c.level1_id
    FROM posts child
    JOIN chain c ON child.reply_to_post_id = c.post_id
)
UPDATE posts p
SET root_post_id = c.root_post_id,
    root_reply_id = c.root_reply_id
FROM chain c
WHERE p.post_id = c.post_id
  AND (p.root_post_id IS DISTINCT FROM c.root_post_id
       OR p.root_reply_id IS DISTINCT FROM c.root_reply_id);

-- Recalibrate top-level post total reply counts and first-level nested reply counts (ignore orphaned children whose first-level parent was deleted)
UPDATE posts p
SET reply_count = sub.cnt
FROM (
    SELECT parent.post_id,
           CASE
               WHEN parent.reply_to_post_id IS NULL THEN (
                   SELECT COUNT(*)::bigint
                   FROM posts r
                   LEFT JOIN posts l1 ON l1.post_id = r.root_reply_id
                   WHERE r.root_post_id = parent.post_id
                     AND r.deleted_at IS NULL
                     AND (r.root_reply_id IS NULL OR l1.deleted_at IS NULL)
               )
               WHEN parent.root_reply_id IS NULL THEN (
                   SELECT COUNT(*)::bigint
                   FROM posts r
                   WHERE r.root_reply_id = parent.post_id
                     AND r.deleted_at IS NULL
               )
               ELSE 0::bigint
           END AS cnt
    FROM posts parent
) sub
WHERE p.post_id = sub.post_id
  AND p.reply_count <> sub.cnt;
