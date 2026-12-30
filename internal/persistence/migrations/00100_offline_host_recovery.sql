-- dataground:up

ALTER TABLE offline_checkpoint_decisions
    DROP CONSTRAINT checkpoint_action_contract,
    ADD CONSTRAINT checkpoint_action_contract CHECK (
        (policy_contract='dataground.offline-checkpoint/v1' AND action IN ('saveCheckpoint','restoreCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v2' AND action IN ('saveWorkspaceCheckpoint','restoreWorkspaceCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v3' AND action IN ('saveHistoryCheckpoint','restoreHistoryCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v4' AND action IN ('saveHostedCheckpoint','restoreHostedCheckpoint'))
        OR (policy_contract='dataground.offline-host-recovery/v1' AND action='recoverHostedCheckpoint')
        OR (policy_contract='dataground.offline-owner-recovery/v1' AND action='replaceOfflineOwner')
        OR (policy_contract='dataground.offline-checkpoint-purge/v1' AND action='purgeExpiredCheckpoint')
    );

ALTER TABLE offline_checkpoints
    DROP CONSTRAINT checkpoint_envelope_size,
    ADD CONSTRAINT checkpoint_envelope_size CHECK (
        (contract='dataground.offline-checkpoint/v1' AND octet_length(envelope) BETWEEN 29 AND 4124)
        OR (contract='dataground.offline-checkpoint/v2' AND octet_length(envelope) BETWEEN 29 AND 33558560)
        OR (contract IN ('dataground.offline-checkpoint/v3','dataground.offline-checkpoint/v4') AND octet_length(envelope) BETWEEN 29 AND 33558560)
    );

ALTER TABLE offline_checkpoint_decisions
    ADD COLUMN source_host text,
    ADD COLUMN destination_host text,
    ADD COLUMN local_host text,
    ADD CONSTRAINT checkpoint_host_scope CHECK (
        CASE WHEN policy_contract IN ('dataground.offline-checkpoint/v4','dataground.offline-host-recovery/v1')
        THEN source_host IS NOT NULL AND destination_host IS NOT NULL AND local_host IS NOT NULL
            AND source_host ~ '^hst_[0-9a-z]{20,32}$' AND destination_host ~ '^hst_[0-9a-z]{20,32}$'
            AND source_host <> destination_host AND local_host IN (source_host,destination_host)
        ELSE source_host IS NULL AND destination_host IS NULL AND local_host IS NULL END
    );

ALTER TABLE offline_checkpoint_consumptions
    ADD COLUMN host_binding bytea,
    ADD COLUMN host_witness bytea,
    ADD CONSTRAINT hosted_start CHECK (
        (host_binding IS NULL AND host_witness IS NULL)
        OR (staged_startup AND host_binding IS NOT NULL AND host_witness IS NOT NULL
            AND octet_length(host_binding)=32 AND octet_length(host_witness)=32)
    );

ALTER TABLE offline_owner_fences
    DROP CONSTRAINT offline_owner_fences_contract_check,
    ADD CONSTRAINT offline_owner_fences_contract_check CHECK (
        contract IN ('dataground.offline-owner-fence/v1','dataground.offline-owner-fence/v2')
    );

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_checkpoint_decisions WHERE source_host IS NOT NULL)
        OR EXISTS (SELECT 1 FROM offline_checkpoints WHERE contract='dataground.offline-checkpoint/v4')
        OR EXISTS (SELECT 1 FROM offline_checkpoint_consumptions WHERE host_binding IS NOT NULL)
        OR EXISTS (SELECT 1 FROM offline_owner_fences WHERE contract='dataground.offline-owner-fence/v2') THEN
        RAISE EXCEPTION 'cannot discard offline checkpoint history';
    END IF;
END; $$;

ALTER TABLE offline_owner_fences
    DROP CONSTRAINT offline_owner_fences_contract_check,
    ADD CONSTRAINT offline_owner_fences_contract_check CHECK (contract='dataground.offline-owner-fence/v1');
ALTER TABLE offline_checkpoint_consumptions DROP COLUMN host_binding, DROP COLUMN host_witness;
ALTER TABLE offline_checkpoint_decisions DROP COLUMN source_host, DROP COLUMN destination_host, DROP COLUMN local_host;

ALTER TABLE offline_checkpoints
    DROP CONSTRAINT checkpoint_envelope_size,
    ADD CONSTRAINT checkpoint_envelope_size CHECK (
        (contract='dataground.offline-checkpoint/v1' AND octet_length(envelope) BETWEEN 29 AND 4124)
        OR (contract='dataground.offline-checkpoint/v2' AND octet_length(envelope) BETWEEN 29 AND 33558560)
        OR (contract='dataground.offline-checkpoint/v3' AND octet_length(envelope) BETWEEN 29 AND 33558560)
    );

ALTER TABLE offline_checkpoint_decisions
    DROP CONSTRAINT checkpoint_action_contract,
    ADD CONSTRAINT checkpoint_action_contract CHECK (
        (policy_contract='dataground.offline-checkpoint/v1' AND action IN ('saveCheckpoint','restoreCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v2' AND action IN ('saveWorkspaceCheckpoint','restoreWorkspaceCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v3' AND action IN ('saveHistoryCheckpoint','restoreHistoryCheckpoint'))
        OR (policy_contract='dataground.offline-owner-recovery/v1' AND action='replaceOfflineOwner')
        OR (policy_contract='dataground.offline-checkpoint-purge/v1' AND action='purgeExpiredCheckpoint')
    );
