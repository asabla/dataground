-- dataground:up

-- Only committed checkpoint effects get a worker receipt. A replacement
-- uses a new lease but never takes ownership of the original turn.
CREATE TABLE offline_invocation_recovery (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    correlation_id text NOT NULL,
    phase text NOT NULL DEFAULT 'effect' CHECK (phase = 'effect'),
    operation_id text NOT NULL,
    effect_id text NOT NULL,
    fencing_token bigint NOT NULL CHECK (fencing_token > 0),
    first_save boolean NOT NULL,
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
        REFERENCES offline_checkpoint_decisions,
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id) REFERENCES offline_checkpoints,
    FOREIGN KEY (isolation_domain_id,operation_id) REFERENCES invocation_runtime_attempts
);

CREATE UNIQUE INDEX one_offline_checkpoint_per_invocation_attempt
    ON offline_invocation_recovery (isolation_domain_id,operation_id) WHERE first_save;

CREATE TRIGGER immutable_offline_invocation_recovery BEFORE UPDATE OR DELETE ON offline_invocation_recovery
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_invocation_recovery) THEN
        RAISE EXCEPTION 'cannot discard offline invocation recovery history';
    END IF;
END; $$;

DROP TABLE offline_invocation_recovery;
