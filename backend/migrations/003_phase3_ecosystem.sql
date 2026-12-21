-- Optional external content reference (e.g. Nomio article share card)
ALTER TABLE posts
    ADD COLUMN IF NOT EXISTS external_ref JSONB;
