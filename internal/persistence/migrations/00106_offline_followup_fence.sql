-- dataground:up

ALTER TABLE offline_followup_decisions DROP CONSTRAINT offline_followup_decisions_contract_check,
    ADD CONSTRAINT offline_followup_decisions_contract_check CHECK
        (contract IN ('dataground.offline-followup/v1','dataground.offline-followup-reconciliation/v1',
                      'dataground.offline-recorded-followup/v1','dataground.offline-relocated-followup/v1'));

-- The immutable reservation identifies the original route and reviewed turn.
-- One signed placement closes that destination even if evidence is missing.
CREATE TABLE offline_followup_fences (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    reservation_id text NOT NULL,
    contract text NOT NULL CHECK (contract='dataground.offline-followup-fence/v1'),
    replacement_host text NOT NULL CHECK (replacement_host ~ '^hst_[0-9a-z]{20,32}$'),
    signature bytea NOT NULL CHECK (octet_length(signature)=64),
    last_fencing_token bigint NOT NULL CHECK (last_fencing_token>0),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,reservation_id)
        REFERENCES offline_followup_reservations(isolation_domain_id,session_id,checkpoint_id,correlation_id)
);

CREATE TRIGGER immutable_followup_fence BEFORE UPDATE OR DELETE ON offline_followup_fences
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_followup_fences)
        OR EXISTS (SELECT 1 FROM offline_followup_decisions WHERE contract='dataground.offline-relocated-followup/v1') THEN
        RAISE EXCEPTION 'cannot discard followup host loss history';
    END IF;
END; $$;

DROP TABLE offline_followup_fences;
ALTER TABLE offline_followup_decisions DROP CONSTRAINT offline_followup_decisions_contract_check,
    ADD CONSTRAINT offline_followup_decisions_contract_check CHECK
        (contract IN ('dataground.offline-followup/v1','dataground.offline-followup-reconciliation/v1',
                      'dataground.offline-recorded-followup/v1'));
