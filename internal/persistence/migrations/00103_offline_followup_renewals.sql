-- dataground:up

-- The worker receipt binds this decision to the exact invocation and fence.
CREATE TABLE offline_followup_renewals (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    correlation_id text NOT NULL,
    reservation_id text NOT NULL,
    phase text NOT NULL DEFAULT 'effect' CHECK (phase='effect'),
    lease_expires_at timestamptz NOT NULL,
    renewed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id)
        REFERENCES offline_invocation_recovery,
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
        REFERENCES offline_followup_decisions,
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,reservation_id)
        REFERENCES offline_followup_reservations(isolation_domain_id,session_id,checkpoint_id,correlation_id)
);

CREATE TRIGGER immutable_followup_renewal BEFORE UPDATE OR DELETE ON offline_followup_renewals
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_followup_renewals) THEN
        RAISE EXCEPTION 'cannot discard offline followup renewal history';
    END IF;
END; $$;

DROP TABLE offline_followup_renewals;
