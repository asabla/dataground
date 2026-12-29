-- dataground:up

ALTER TABLE offline_checkpoint_decisions
    DROP CONSTRAINT checkpoint_action_contract,
    ADD CONSTRAINT checkpoint_action_contract CHECK (
        (policy_contract='dataground.offline-checkpoint/v1' AND action IN ('saveCheckpoint','restoreCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v2' AND action IN ('saveWorkspaceCheckpoint','restoreWorkspaceCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v3' AND action IN ('saveHistoryCheckpoint','restoreHistoryCheckpoint'))
    );

ALTER TABLE offline_checkpoints
    DROP CONSTRAINT checkpoint_envelope_size,
    ADD CONSTRAINT checkpoint_envelope_size CHECK (
        (contract='dataground.offline-checkpoint/v1' AND octet_length(envelope) BETWEEN 29 AND 4124)
        OR (contract='dataground.offline-checkpoint/v2' AND octet_length(envelope) BETWEEN 29 AND 33558560)
        OR (contract='dataground.offline-checkpoint/v3' AND octet_length(envelope) BETWEEN 29 AND 33558560)
    );

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_checkpoint_decisions WHERE policy_contract='dataground.offline-checkpoint/v3')
        OR EXISTS (SELECT 1 FROM offline_checkpoints WHERE contract='dataground.offline-checkpoint/v3') THEN
        RAISE EXCEPTION 'cannot discard offline checkpoint history';
    END IF;
END; $$;

ALTER TABLE offline_checkpoint_decisions
    DROP CONSTRAINT checkpoint_action_contract,
    ADD CONSTRAINT checkpoint_action_contract CHECK (
        (policy_contract='dataground.offline-checkpoint/v1' AND action IN ('saveCheckpoint','restoreCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v2' AND action IN ('saveWorkspaceCheckpoint','restoreWorkspaceCheckpoint'))
    );

ALTER TABLE offline_checkpoints
    DROP CONSTRAINT checkpoint_envelope_size,
    ADD CONSTRAINT checkpoint_envelope_size CHECK (
        (contract='dataground.offline-checkpoint/v1' AND octet_length(envelope) BETWEEN 29 AND 4124)
        OR (contract='dataground.offline-checkpoint/v2' AND octet_length(envelope) BETWEEN 29 AND 33558560)
    );
