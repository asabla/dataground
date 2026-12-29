-- dataground:up

ALTER TABLE offline_checkpoint_decisions
    DROP CONSTRAINT checkpoint_action_contract,
    ADD CONSTRAINT checkpoint_action_contract CHECK (
        (policy_contract='dataground.offline-checkpoint/v1' AND action IN ('saveCheckpoint','restoreCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v2' AND action IN ('saveWorkspaceCheckpoint','restoreWorkspaceCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v3' AND action IN ('saveHistoryCheckpoint','restoreHistoryCheckpoint'))
        OR (policy_contract='dataground.offline-owner-recovery/v1' AND action='replaceOfflineOwner')
        OR (policy_contract='dataground.offline-checkpoint-purge/v1' AND action='purgeExpiredCheckpoint')
    );

-- Legacy rows retain their original lifetime and associated data.
ALTER TABLE offline_checkpoints
    ADD COLUMN key_generation bigint,
    ADD COLUMN key_fingerprint bytea,
    ADD COLUMN expires_at timestamptz,
    ADD COLUMN purge_correlation text,
    ALTER COLUMN envelope DROP NOT NULL,
    ADD CONSTRAINT checkpoint_lifetime CHECK (
        (key_generation IS NULL AND key_fingerprint IS NULL AND expires_at IS NULL AND purge_correlation IS NULL)
        OR (key_generation IS NOT NULL AND key_generation > 0
            AND key_fingerprint IS NOT NULL AND octet_length(key_fingerprint)=32
            AND expires_at IS NOT NULL AND expires_at > saved_at AND isfinite(expires_at))
    ),
    ADD CONSTRAINT checkpoint_purge CHECK ((envelope IS NULL) = (purge_correlation IS NOT NULL)),
    ADD CONSTRAINT checkpoint_purge_decision FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,purge_correlation,phase)
        REFERENCES offline_checkpoint_decisions;

CREATE INDEX offline_checkpoint_latest_key ON offline_checkpoints (isolation_domain_id,key_generation DESC)
    WHERE key_generation IS NOT NULL;
CREATE INDEX offline_checkpoint_keys ON offline_checkpoints (isolation_domain_id,key_fingerprint,key_generation)
    WHERE key_fingerprint IS NOT NULL;
CREATE INDEX offline_checkpoint_expiry ON offline_checkpoints (isolation_domain_id,expires_at)
    WHERE envelope IS NOT NULL AND expires_at IS NOT NULL;

-- Only the payload may be erased. The original key generation, expiry,
-- identity and decision links remain immutable even after purging.
CREATE FUNCTION enforce_checkpoint_lifetime() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='INSERT' THEN
        IF NEW.key_generation IS NULL OR NEW.envelope IS NULL THEN
            RAISE EXCEPTION 'new checkpoints require a lifetime and payload';
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP='UPDATE' AND OLD.envelope IS NOT NULL AND NEW.envelope IS NULL
        AND OLD.expires_at <= clock_timestamp()
        AND ROW(OLD.isolation_domain_id,OLD.session_id,OLD.checkpoint_id,OLD.correlation_id,OLD.phase,
                OLD.contract,OLD.saved_at,OLD.expires_at,OLD.key_generation,OLD.key_fingerprint)
            IS NOT DISTINCT FROM
            ROW(NEW.isolation_domain_id,NEW.session_id,NEW.checkpoint_id,NEW.correlation_id,NEW.phase,
                NEW.contract,NEW.saved_at,NEW.expires_at,NEW.key_generation,NEW.key_fingerprint)
        AND EXISTS (SELECT 1 FROM offline_checkpoint_decisions d
            WHERE d.isolation_domain_id=OLD.isolation_domain_id AND d.session_id=OLD.session_id
              AND d.checkpoint_id=OLD.checkpoint_id AND d.correlation_id=NEW.purge_correlation
              AND d.phase='effect' AND d.action='purgeExpiredCheckpoint' AND d.outcome='allowed') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'offline checkpoint records are immutable except for authorized expiry';
END; $$;

DROP TRIGGER immutable_checkpoint ON offline_checkpoints;
CREATE TRIGGER immutable_checkpoint BEFORE INSERT OR UPDATE OR DELETE ON offline_checkpoints
    FOR EACH ROW EXECUTE FUNCTION enforce_checkpoint_lifetime();

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_checkpoints WHERE key_generation IS NOT NULL)
        OR EXISTS (SELECT 1 FROM offline_checkpoint_decisions WHERE policy_contract='dataground.offline-checkpoint-purge/v1') THEN
        RAISE EXCEPTION 'cannot discard offline checkpoint history';
    END IF;
END; $$;

DROP TRIGGER immutable_checkpoint ON offline_checkpoints;
DROP FUNCTION enforce_checkpoint_lifetime();
ALTER TABLE offline_checkpoints DROP COLUMN key_generation, DROP COLUMN key_fingerprint,
    DROP COLUMN expires_at, DROP COLUMN purge_correlation, ALTER COLUMN envelope SET NOT NULL;
CREATE TRIGGER immutable_checkpoint BEFORE UPDATE OR DELETE ON offline_checkpoints
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();

ALTER TABLE offline_checkpoint_decisions
    DROP CONSTRAINT checkpoint_action_contract,
    ADD CONSTRAINT checkpoint_action_contract CHECK (
        (policy_contract='dataground.offline-checkpoint/v1' AND action IN ('saveCheckpoint','restoreCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v2' AND action IN ('saveWorkspaceCheckpoint','restoreWorkspaceCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v3' AND action IN ('saveHistoryCheckpoint','restoreHistoryCheckpoint'))
        OR (policy_contract='dataground.offline-owner-recovery/v1' AND action='replaceOfflineOwner')
    );
