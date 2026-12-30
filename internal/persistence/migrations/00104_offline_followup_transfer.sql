-- dataground:up

ALTER TABLE offline_followup_decisions DROP CONSTRAINT offline_followup_decisions_contract_check,
    ADD CONSTRAINT offline_followup_decisions_contract_check CHECK
        (contract IN ('dataground.offline-followup/v1','dataground.offline-followup-reconciliation/v1'));

-- Independent owner evidence is historical. It never grants a worker the
-- right to use the native connection or resolve a reservation by itself.
CREATE TABLE offline_followup_observations (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    reservation_id text NOT NULL,
    launch_id text NOT NULL,
    evidence_digest bytea NOT NULL CHECK (octet_length(evidence_digest)=32),
    status text NOT NULL CHECK (status IN ('completed','interrupted','failed')),
    observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,reservation_id)
        REFERENCES offline_followup_reservations(isolation_domain_id,session_id,checkpoint_id,correlation_id)
);

CREATE TABLE offline_followup_transfers (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    reservation_id text NOT NULL,
    correlation_id text NOT NULL,
    fencing_token bigint NOT NULL CHECK (fencing_token>0),
    phase text NOT NULL DEFAULT 'effect' CHECK (phase='effect'),
    transferred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id,fencing_token),
    UNIQUE (isolation_domain_id,session_id,checkpoint_id,correlation_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,reservation_id)
        REFERENCES offline_followup_reservations(isolation_domain_id,session_id,checkpoint_id,correlation_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
        REFERENCES offline_followup_decisions,
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id)
        REFERENCES offline_invocation_recovery DEFERRABLE INITIALLY DEFERRED
);

ALTER TABLE offline_followup_outcomes ADD COLUMN transfer_id text,
    ADD FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,transfer_id)
        REFERENCES offline_followup_transfers(isolation_domain_id,session_id,checkpoint_id,correlation_id);

CREATE TRIGGER immutable_followup_observation BEFORE UPDATE OR DELETE ON offline_followup_observations
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();
CREATE TRIGGER immutable_followup_transfer BEFORE UPDATE OR DELETE ON offline_followup_transfers
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_followup_observations)
        OR EXISTS (SELECT 1 FROM offline_followup_decisions WHERE contract='dataground.offline-followup-reconciliation/v1') THEN
        RAISE EXCEPTION 'cannot discard offline followup transfer history';
    END IF;
END; $$;

ALTER TABLE offline_followup_outcomes DROP COLUMN transfer_id;
DROP TABLE offline_followup_transfers, offline_followup_observations;
ALTER TABLE offline_followup_decisions DROP CONSTRAINT offline_followup_decisions_contract_check,
    ADD CONSTRAINT offline_followup_decisions_contract_check CHECK (contract='dataground.offline-followup/v1');
