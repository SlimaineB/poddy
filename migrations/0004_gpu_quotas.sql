-- GPU quotas are counted in whole devices regardless of the vendor resource
-- name used by templates (for example nvidia.com/gpu or amd.com/gpu).
SET LOCAL search_path TO poddy, public;

ALTER TABLE user_quotas
    ADD COLUMN IF NOT EXISTS gpu text NOT NULL DEFAULT '';

ALTER TABLE team_quotas
    ADD COLUMN IF NOT EXISTS gpu text NOT NULL DEFAULT '';
