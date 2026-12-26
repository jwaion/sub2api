-- Existing offers retain their old terms for audit. Only a new administrator
-- authorization can enroll them in the uniform distribution pricing model.
ALTER TABLE subsite_groups
    ADD COLUMN IF NOT EXISTS distribution_authorized BOOLEAN NOT NULL DEFAULT FALSE;
