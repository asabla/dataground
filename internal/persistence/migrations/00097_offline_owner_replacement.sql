-- dataground:up

ALTER TABLE offline_checkpoint_decisions
    DROP CONSTRAINT checkpoint_action_contract,
    ADD CONSTRAINT checkpoint_action_contract CHECK (
        (policy_contract='dataground.offline-checkpoint/v1' AND action IN ('saveCheckpoint','restoreCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v2' AND action IN ('saveWorkspaceCheckpoint','restoreWorkspaceCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v3' AND action IN ('saveHistoryCheckpoint','restoreHistoryCheckpoint'))
        OR (policy_contract='dataground.offline-owner-recovery/v1' AND action='replaceOfflineOwner')
    );

CREATE TABLE offline_owner_replacements (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    prior_attempt text NOT NULL,
    correlation_id text NOT NULL CHECK (correlation_id <> prior_attempt),
    phase text NOT NULL DEFAULT 'effect' CHECK (phase='effect'),
    confirmed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id) REFERENCES offline_checkpoint_consumptions,
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase) REFERENCES offline_checkpoint_decisions,
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,prior_attempt,phase) REFERENCES offline_checkpoint_decisions
);

CREATE TRIGGER immutable_owner_replacement BEFORE UPDATE OR DELETE ON offline_owner_replacements
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_checkpoint_decisions WHERE policy_contract='dataground.offline-owner-recovery/v1') THEN
        RAISE EXCEPTION 'cannot discard offline checkpoint history';
    END IF;
END; $$;

DROP TABLE offline_owner_replacements;

ALTER TABLE offline_checkpoint_decisions
    DROP CONSTRAINT checkpoint_action_contract,
    ADD CONSTRAINT checkpoint_action_contract CHECK (
        (policy_contract='dataground.offline-checkpoint/v1' AND action IN ('saveCheckpoint','restoreCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v2' AND action IN ('saveWorkspaceCheckpoint','restoreWorkspaceCheckpoint'))
        OR (policy_contract='dataground.offline-checkpoint/v3' AND action IN ('saveHistoryCheckpoint','restoreHistoryCheckpoint'))
    );
