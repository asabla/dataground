-- dataground:up

-- The initial controller owns one bound turn. A replacement can recover its
-- receipts, but cannot associate another native handle with the same session.
CREATE TABLE session_steering_targets (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL CHECK (session_id ~ '^ses_[0-9a-z]{20,32}$'),
    service_id text NOT NULL,
    revision_id text NOT NULL,
    turn_id text NOT NULL CHECK (turn_id ~ '^trn_[0-9a-z]{20,32}$'),
    PRIMARY KEY (isolation_domain_id, session_id),
    FOREIGN KEY (isolation_domain_id, revision_id)
        REFERENCES service_revisions (isolation_domain_id, id)
);

-- A numbered entry is a reservation. Unnumbered attempts include refusals
-- and replays. Only the original reservation can acquire an effect decision.
CREATE TABLE session_steering_decisions (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    id text NOT NULL,
    command_id text NOT NULL CHECK (command_id ~ '^cmd_[0-9a-z]{20,32}$'),
    connection_id text NOT NULL CHECK (connection_id ~ '^con_[0-9a-z]{20,32}$'),
    client_sequence bigint NOT NULL CHECK (client_sequence > 0),
    expected_version bigint NOT NULL CHECK (expected_version >= 0),
    actor_id text NOT NULL,
    actor_kind text NOT NULL,
    correlation_id text NOT NULL,
    phase text NOT NULL CHECK (phase IN ('entry','effect')),
    policy_contract text NOT NULL CHECK (policy_contract='dataground.session-steering-policy/v1'),
    policy_set_id text,
    policy_digest text,
    outcome text NOT NULL CHECK (outcome IN ('allowed','denied','unavailable')),
    server_sequence bigint CHECK (server_sequence > 0 AND server_sequence-1=expected_version),
    input_digest bytea CHECK (octet_length(input_digest)=32),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id, session_id, id),
    FOREIGN KEY (isolation_domain_id, session_id) REFERENCES session_steering_targets,
    UNIQUE (isolation_domain_id, session_id, phase, server_sequence),
    CHECK ((policy_set_id IS NOT NULL AND policy_digest IS NOT NULL AND policy_digest ~ '^sha256:[0-9a-f]{64}$')
        OR (outcome='unavailable' AND policy_set_id IS NULL AND policy_digest IS NULL)),
    CHECK ((phase='entry' AND server_sequence IS NULL AND input_digest IS NULL)
        OR (phase='entry' AND server_sequence IS NOT NULL AND outcome='allowed' AND input_digest IS NOT NULL)
        OR (phase='effect' AND server_sequence IS NOT NULL AND input_digest IS NULL))
);

CREATE UNIQUE INDEX session_steering_command ON session_steering_decisions
    (isolation_domain_id, session_id, command_id) WHERE phase='entry' AND server_sequence IS NOT NULL;
CREATE UNIQUE INDEX session_steering_client ON session_steering_decisions
    (isolation_domain_id, session_id, connection_id, client_sequence) WHERE phase='entry' AND server_sequence IS NOT NULL;

CREATE TABLE session_steering_acknowledgements (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    effect_id text NOT NULL,
    acknowledged_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id, session_id, effect_id),
    FOREIGN KEY (isolation_domain_id, session_id, effect_id) REFERENCES session_steering_decisions
);

CREATE FUNCTION reject_steering_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'session steering records are append only';
END;
$$;

CREATE TRIGGER immutable_steering_target BEFORE UPDATE OR DELETE ON session_steering_targets
    FOR EACH ROW EXECUTE FUNCTION reject_steering_mutation();
CREATE TRIGGER immutable_steering_decision BEFORE UPDATE OR DELETE ON session_steering_decisions
    FOR EACH ROW EXECUTE FUNCTION reject_steering_mutation();
CREATE TRIGGER immutable_steering_acknowledgement BEFORE UPDATE OR DELETE ON session_steering_acknowledgements
    FOR EACH ROW EXECUTE FUNCTION reject_steering_mutation();

-- dataground:down
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM session_steering_targets) THEN
        RAISE EXCEPTION 'cannot remove session steering history';
    END IF;
END; $$;

DROP TABLE session_steering_acknowledgements, session_steering_decisions, session_steering_targets;
DROP FUNCTION reject_steering_mutation();
