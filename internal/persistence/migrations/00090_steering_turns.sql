-- dataground:up

-- Keep old writers out between copying roots and attributing decisions.
LOCK TABLE session_steering_targets IN SHARE ROW EXCLUSIVE MODE;

-- The original target remains the immutable session root and lock row.
CREATE TABLE session_steering_turns (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    turn_id text NOT NULL CHECK (turn_id ~ '^trn_[0-9a-z]{20,32}$'),
    ordinal bigint NOT NULL CHECK (ordinal >= 1),
    PRIMARY KEY (isolation_domain_id, session_id, turn_id),
    UNIQUE (isolation_domain_id, session_id, ordinal),
    FOREIGN KEY (isolation_domain_id, session_id) REFERENCES session_steering_targets
);

INSERT INTO session_steering_turns (isolation_domain_id, session_id, turn_id, ordinal)
    SELECT isolation_domain_id, session_id, turn_id, 1 FROM session_steering_targets;

-- Backfill every historical decision, including refusals and receipt reads.
-- The migration transaction holds an exclusive table lock through commit.
ALTER TABLE session_steering_decisions ADD COLUMN turn_id text;
ALTER TABLE session_steering_decisions DISABLE TRIGGER immutable_steering_decision;
UPDATE session_steering_decisions d SET turn_id=t.turn_id
    FROM session_steering_targets t
    WHERE t.isolation_domain_id=d.isolation_domain_id AND t.session_id=d.session_id;
ALTER TABLE session_steering_decisions ENABLE TRIGGER immutable_steering_decision;
ALTER TABLE session_steering_decisions ALTER COLUMN turn_id SET NOT NULL,
    ADD FOREIGN KEY (isolation_domain_id, session_id, turn_id) REFERENCES session_steering_turns;

CREATE TABLE session_steering_retirements (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    turn_id text NOT NULL,
    server_version bigint NOT NULL CHECK (server_version >= 0),
    terminal_outcome text NOT NULL CHECK (terminal_outcome IN ('succeeded','failed','interrupted')),
    withheld_entry_id text,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id, session_id, turn_id),
    FOREIGN KEY (isolation_domain_id, session_id, turn_id) REFERENCES session_steering_turns,
    UNIQUE (isolation_domain_id, session_id, withheld_entry_id),
    FOREIGN KEY (isolation_domain_id, session_id, withheld_entry_id) REFERENCES session_steering_decisions
);

CREATE TRIGGER immutable_steering_turn BEFORE UPDATE OR DELETE ON session_steering_turns
    FOR EACH ROW EXECUTE FUNCTION reject_steering_mutation();
CREATE TRIGGER immutable_steering_retirement BEFORE UPDATE OR DELETE ON session_steering_retirements
    FOR EACH ROW EXECUTE FUNCTION reject_steering_mutation();

-- dataground:down
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM session_steering_retirements)
       OR EXISTS (SELECT 1 FROM session_steering_turns WHERE ordinal > 1) THEN
        RAISE EXCEPTION 'cannot discard steering handoff history';
    END IF;
END; $$;

DROP TABLE session_steering_retirements;
ALTER TABLE session_steering_decisions DROP COLUMN turn_id;
DROP TABLE session_steering_turns;
