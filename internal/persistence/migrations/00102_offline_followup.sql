-- dataground:up

-- The referenced restore decision identifies the actor, checkpoint and
-- host route. This separate decision authorizes only the new input.
CREATE TABLE offline_followup_decisions (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    correlation_id text NOT NULL,
    phase text NOT NULL CHECK (phase IN ('entry','effect')),
    turn_id text NOT NULL CHECK (turn_id ~ '^trn_[0-9a-z]{20,32}$'),
    prompt_digest bytea NOT NULL CHECK (octet_length(prompt_digest)=32),
    contract text NOT NULL CHECK (contract='dataground.offline-followup/v1'),
    policy_set_id text,
    policy_digest text,
    outcome text NOT NULL CHECK (outcome IN ('allowed','denied','unavailable')),
    decided_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
        REFERENCES offline_checkpoint_decisions,
    CHECK ((policy_set_id IS NOT NULL AND policy_digest IS NOT NULL AND policy_digest ~ '^sha256:[0-9a-f]{64}$')
        OR (outcome='unavailable' AND policy_set_id IS NULL AND policy_digest IS NULL))
);

CREATE TABLE offline_followup_reservations (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    correlation_id text NOT NULL,
    phase text NOT NULL DEFAULT 'effect' CHECK (phase='effect'),
    turn_id text NOT NULL,
    reserved_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id),
    UNIQUE (isolation_domain_id,session_id,turn_id),
    UNIQUE (isolation_domain_id,session_id,checkpoint_id,correlation_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id) REFERENCES offline_checkpoint_attachments,
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase) REFERENCES offline_followup_decisions,
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id) REFERENCES offline_invocation_recovery
        DEFERRABLE INITIALLY DEFERRED
);

-- No outcome means unknown, including loss of the start acknowledgement.
CREATE TABLE offline_followup_outcomes (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    correlation_id text NOT NULL,
    status text NOT NULL CHECK (status IN ('completed','interrupted','failed')),
    observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id)
        REFERENCES offline_followup_reservations(isolation_domain_id,session_id,checkpoint_id,correlation_id)
);

CREATE TRIGGER immutable_followup_decision BEFORE UPDATE OR DELETE ON offline_followup_decisions
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();
CREATE TRIGGER immutable_followup_reservation BEFORE UPDATE OR DELETE ON offline_followup_reservations
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();
CREATE TRIGGER immutable_followup_outcome BEFORE UPDATE OR DELETE ON offline_followup_outcomes
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_followup_decisions) THEN
        RAISE EXCEPTION 'cannot discard offline followup history';
    END IF;
END; $$;

DROP TABLE offline_followup_outcomes, offline_followup_reservations, offline_followup_decisions;
