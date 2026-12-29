-- dataground:up

-- Older turns remain readable. We cannot invent proof of a surviving
-- adapter for those turns. Reject old writers after the upgrade.
ALTER TABLE session_steering_turns
    ADD COLUMN binding_digest bytea,
    ADD CONSTRAINT steering_binding_required CHECK
        (binding_digest IS NOT NULL AND octet_length(binding_digest)=32) NOT VALID,
    ADD UNIQUE (isolation_domain_id, binding_digest);

CREATE TABLE session_steering_owners (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    turn_id text NOT NULL,
    generation bigint NOT NULL CHECK (generation > 0),
    owner_id text NOT NULL CHECK (owner_id ~ '^own_[0-9a-f]{20}$'),
    acquired_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (isolation_domain_id, session_id, turn_id, generation),
    UNIQUE (isolation_domain_id, session_id, turn_id, owner_id),
    FOREIGN KEY (isolation_domain_id, session_id, turn_id) REFERENCES session_steering_turns
);

CREATE TRIGGER immutable_steering_owner BEFORE DELETE OR UPDATE OF
    isolation_domain_id, session_id, turn_id, generation, owner_id, acquired_at ON session_steering_owners
    FOR EACH ROW EXECUTE FUNCTION reject_steering_mutation();

ALTER TABLE session_steering_decisions
    ADD COLUMN owner_id text,
    ADD FOREIGN KEY (isolation_domain_id, session_id, turn_id, owner_id)
        REFERENCES session_steering_owners (isolation_domain_id, session_id, turn_id, owner_id),
    ADD CONSTRAINT steering_command_owner CHECK
        (server_sequence IS NULL OR owner_id IS NOT NULL) NOT VALID;

ALTER TABLE session_steering_retirements
    ADD COLUMN owner_id text,
    ADD FOREIGN KEY (isolation_domain_id, session_id, turn_id, owner_id)
        REFERENCES session_steering_owners (isolation_domain_id, session_id, turn_id, owner_id),
    ADD CONSTRAINT steering_retirement_owner CHECK (owner_id IS NOT NULL) NOT VALID;

-- dataground:down
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM session_steering_owners) THEN
        RAISE EXCEPTION 'cannot discard steering ownership history';
    END IF;
END; $$;

ALTER TABLE session_steering_retirements DROP COLUMN owner_id;
ALTER TABLE session_steering_decisions DROP COLUMN owner_id;
DROP TABLE session_steering_owners;
ALTER TABLE session_steering_turns DROP COLUMN binding_digest;
