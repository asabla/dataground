-- dataground:up

CREATE TABLE offline_owner_fences (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    prior_attempt text NOT NULL,
    phase text NOT NULL DEFAULT 'effect' CHECK (phase='effect'),
    contract text NOT NULL CHECK (contract='dataground.offline-owner-fence/v1'),
    binding bytea NOT NULL CHECK (octet_length(binding)=32),
    witness_key bytea NOT NULL CHECK (octet_length(witness_key)=32),
    signature bytea NOT NULL CHECK (octet_length(signature)=64),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id),
    UNIQUE (isolation_domain_id,session_id,checkpoint_id,prior_attempt,witness_key),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id) REFERENCES offline_checkpoint_consumptions,
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,prior_attempt,phase) REFERENCES offline_checkpoint_decisions
);

CREATE TRIGGER immutable_owner_fence BEFORE UPDATE OR DELETE ON offline_owner_fences
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();

-- Earlier replacements retain their original evidence. Old writers cannot
-- create a new replacement without supplying its exact witness.
ALTER TABLE offline_owner_replacements
    ADD COLUMN witness_key bytea,
    ADD CONSTRAINT replacement_requires_witness CHECK (witness_key IS NOT NULL) NOT VALID,
    ADD FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,prior_attempt,witness_key) REFERENCES offline_owner_fences
        (isolation_domain_id,session_id,checkpoint_id,prior_attempt,witness_key);

-- A pre-upgrade supervisor also holds the checkpoint row lock, but its
-- pending-owner query cannot see a fence during the gap before replacement.
CREATE FUNCTION reject_fenced_attachment() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM offline_owner_fences f
        LEFT JOIN offline_owner_replacements r USING (isolation_domain_id,session_id,checkpoint_id)
        WHERE f.isolation_domain_id=NEW.isolation_domain_id AND f.session_id=NEW.session_id
          AND f.checkpoint_id=NEW.checkpoint_id AND r.correlation_id IS NULL) THEN
        RAISE EXCEPTION 'offline owner has been fenced';
    END IF;
    RETURN NEW;
END; $$;

CREATE TRIGGER fenced_attachment BEFORE INSERT ON offline_checkpoint_attachments
    FOR EACH ROW EXECUTE FUNCTION reject_fenced_attachment();

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_owner_fences) THEN
        RAISE EXCEPTION 'cannot discard offline checkpoint history';
    END IF;
END; $$;

DROP TRIGGER fenced_attachment ON offline_checkpoint_attachments;
DROP FUNCTION reject_fenced_attachment();
ALTER TABLE offline_owner_replacements DROP COLUMN witness_key;
DROP TABLE offline_owner_fences;
