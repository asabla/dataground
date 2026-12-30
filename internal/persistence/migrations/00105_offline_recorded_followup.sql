-- dataground:up

ALTER TABLE offline_followup_decisions DROP CONSTRAINT offline_followup_decisions_contract_check,
    ADD CONSTRAINT offline_followup_decisions_contract_check CHECK
        (contract IN ('dataground.offline-followup/v1','dataground.offline-followup-reconciliation/v1',
                      'dataground.offline-recorded-followup/v1'));

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_followup_decisions WHERE contract='dataground.offline-recorded-followup/v1') THEN
        RAISE EXCEPTION 'cannot discard recorded followup decisions';
    END IF;
END; $$;

ALTER TABLE offline_followup_decisions DROP CONSTRAINT offline_followup_decisions_contract_check,
    ADD CONSTRAINT offline_followup_decisions_contract_check CHECK
        (contract IN ('dataground.offline-followup/v1','dataground.offline-followup-reconciliation/v1'));
