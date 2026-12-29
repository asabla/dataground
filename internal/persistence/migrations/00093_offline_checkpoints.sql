-- dataground:up

CREATE TABLE offline_checkpoint_decisions (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    correlation_id text NOT NULL,
    phase text NOT NULL CHECK (phase IN ('entry','effect')),
    action text NOT NULL CHECK (action IN ('saveCheckpoint','restoreCheckpoint')),
    actor_id text NOT NULL,
    actor_kind text NOT NULL,
    policy_contract text NOT NULL CHECK (policy_contract='dataground.offline-checkpoint/v1'),
    policy_set_id text,
    policy_digest text,
    outcome text NOT NULL CHECK (outcome IN ('allowed','denied','unavailable')),
    decided_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase),
    CHECK ((policy_set_id IS NOT NULL AND policy_digest IS NOT NULL AND policy_digest ~ '^sha256:[0-9a-f]{64}$')
        OR (outcome='unavailable' AND policy_set_id IS NULL AND policy_digest IS NULL))
);

CREATE TABLE offline_checkpoints (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL CHECK (checkpoint_id ~ '^cpt_[0-9a-z]{20,32}$'),
    correlation_id text NOT NULL,
    phase text NOT NULL DEFAULT 'effect' CHECK (phase='effect'),
    envelope bytea NOT NULL CHECK (octet_length(envelope) BETWEEN 29 AND 4124),
    saved_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase) REFERENCES offline_checkpoint_decisions
);

CREATE TABLE offline_checkpoint_consumptions (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    correlation_id text NOT NULL,
    phase text NOT NULL DEFAULT 'effect' CHECK (phase='effect'),
    consumed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id) REFERENCES offline_checkpoints,
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase) REFERENCES offline_checkpoint_decisions
);

CREATE FUNCTION reject_checkpoint_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'offline checkpoint records are append only';
END;
$$;

CREATE TRIGGER immutable_checkpoint_decision BEFORE UPDATE OR DELETE ON offline_checkpoint_decisions
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();
CREATE TRIGGER immutable_checkpoint BEFORE UPDATE OR DELETE ON offline_checkpoints
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();
CREATE TRIGGER immutable_checkpoint_consumption BEFORE UPDATE OR DELETE ON offline_checkpoint_consumptions
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();

-- dataground:down
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_checkpoint_decisions) THEN
        RAISE EXCEPTION 'cannot discard offline checkpoint history';
    END IF;
END; $$;

DROP TABLE offline_checkpoint_consumptions, offline_checkpoints, offline_checkpoint_decisions;
DROP FUNCTION reject_checkpoint_mutation();
