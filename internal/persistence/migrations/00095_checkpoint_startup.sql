-- dataground:up

-- Only a split restore withholds the continuation for a later attachment.
ALTER TABLE offline_checkpoint_consumptions
    ADD COLUMN staged_startup boolean NOT NULL DEFAULT false;

CREATE TABLE offline_checkpoint_attachments (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    checkpoint_id text NOT NULL,
    correlation_id text NOT NULL,
    phase text NOT NULL DEFAULT 'effect' CHECK (phase='effect'),
    attached_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id,session_id,checkpoint_id),
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id) REFERENCES offline_checkpoint_consumptions,
    FOREIGN KEY (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase) REFERENCES offline_checkpoint_decisions
);

CREATE TRIGGER immutable_checkpoint_attachment BEFORE UPDATE OR DELETE ON offline_checkpoint_attachments
    FOR EACH ROW EXECUTE FUNCTION reject_checkpoint_mutation();

-- dataground:down

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM offline_checkpoint_consumptions WHERE staged_startup)
        OR EXISTS (SELECT 1 FROM offline_checkpoint_attachments) THEN
        RAISE EXCEPTION 'cannot discard offline checkpoint history';
    END IF;
END; $$;

DROP TABLE offline_checkpoint_attachments;
ALTER TABLE offline_checkpoint_consumptions DROP COLUMN staged_startup;
