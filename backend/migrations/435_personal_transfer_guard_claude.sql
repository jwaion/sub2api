-- A personal Claude stream may still incur charges after the client leaves.
-- Keep the guard on the existing lease so charging and release remain atomic.
ALTER TABLE personal_transfer_leases
    ADD COLUMN IF NOT EXISTS claude_drain_pending BOOLEAN NOT NULL DEFAULT FALSE;
