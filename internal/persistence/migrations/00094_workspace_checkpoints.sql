-- dataground:up

ALTER TABLE offline_checkpoint_decisions
    DROP CONSTRAINT offline_checkpoint_decisions_action_check,
    DROP CONSTRAINT offline_checkpoint_decisions_policy_contract_check,
    ADD CONSTRAINT checkpoint_action_contract CHECK (
        (policy_contract='dataground.offline-checkpoint/v1' AND action IN ('saveCheckpoint','restoreCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v2' AND action IN ('saveWorkspaceCheckpoint','restoreWorkspaceCheckpoint'))
    );

-- Both versions share one immutable identity and consumption receipt. The
-- v2 limit includes 4 framing bytes, 4096 metadata bytes, 32 MiB and GCM overhead.
ALTER TABLE offline_checkpoints
    ADD COLUMN contract text NOT NULL DEFAULT 'dataground.offline-checkpoint/v1',
    DROP CONSTRAINT offline_checkpoints_envelope_check,
    ADD CONSTRAINT checkpoint_envelope_size CHECK (
        (contract='dataground.offline-checkpoint/v1' AND octet_length(envelope) BETWEEN 29 AND 4124)
        OR (contract='dataground.offline-checkpoint/v2' AND octet_length(envelope) BETWEEN 29 AND 33558560)
    );

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_checkpoint_decisions WHERE policy_contract='dataground.offline-checkpoint/v2')
        OR EXISTS (SELECT 1 FROM offline_checkpoints WHERE contract='dataground.offline-checkpoint/v2') THEN
        RAISE EXCEPTION 'cannot discard offline checkpoint history';
    END IF;
END; $$;

ALTER TABLE offline_checkpoints
    DROP CONSTRAINT checkpoint_envelope_size,
    DROP COLUMN contract,
    ADD CONSTRAINT offline_checkpoints_envelope_check CHECK (octet_length(envelope) BETWEEN 29 AND 4124);
ALTER TABLE offline_checkpoint_decisions
    DROP CONSTRAINT checkpoint_action_contract,
    ADD CONSTRAINT offline_checkpoint_decisions_action_check CHECK (action IN ('saveCheckpoint','restoreCheckpoint')),
    ADD CONSTRAINT offline_checkpoint_decisions_policy_contract_check CHECK (policy_contract='dataground.offline-checkpoint/v1');
