-- dataground:up

CREATE TABLE session_steering_expirations (
    isolation_domain_id text NOT NULL,
    session_id text NOT NULL,
    turn_id text NOT NULL,
    generation bigint NOT NULL,
    server_version bigint NOT NULL CHECK (server_version >= 0),
    last_status text CHECK (last_status IN ('unknown','acknowledged','withheld')),
    withheld_entry_id text,
    observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (isolation_domain_id, session_id, turn_id, generation),
    FOREIGN KEY (isolation_domain_id, session_id, turn_id, generation) REFERENCES session_steering_owners,
    UNIQUE (isolation_domain_id, session_id, withheld_entry_id),
    FOREIGN KEY (isolation_domain_id, session_id, withheld_entry_id) REFERENCES session_steering_decisions,
    CHECK ((server_version=0) = (last_status IS NULL)),
    CHECK (withheld_entry_id IS NULL OR last_status IS NOT DISTINCT FROM 'withheld')
);

CREATE TRIGGER immutable_steering_expiration BEFORE UPDATE OR DELETE ON session_steering_expirations
    FOR EACH ROW EXECUTE FUNCTION reject_steering_mutation();

-- dataground:down
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM session_steering_expirations) THEN
        RAISE EXCEPTION 'cannot discard steering expiration history';
    END IF;
END; $$;

DROP TABLE session_steering_expirations;
