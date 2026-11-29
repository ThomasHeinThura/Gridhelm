CREATE TABLE portal_roles (
    issuer text NOT NULL,
    subject text NOT NULL,
    role text NOT NULL CHECK (role IN ('operator','viewer')),
    PRIMARY KEY (issuer,subject)
);

CREATE TABLE deployment_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    deployment_id uuid NOT NULL REFERENCES deployments(id),
    state text NOT NULL,
    detail text NOT NULL,
    actor text NOT NULL,
    observed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX deployment_events_lookup ON deployment_events(deployment_id,id DESC);

CREATE FUNCTION record_deployment_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO deployment_events(deployment_id,state,detail,actor)
    VALUES(NEW.id,NEW.state,NEW.detail,
        COALESCE(NULLIF(current_setting('gridhelm.actor', true),''), 'worker'));
    RETURN NEW;
END;
$$;
CREATE TRIGGER deployment_created AFTER INSERT ON deployments
FOR EACH ROW EXECUTE FUNCTION record_deployment_event();
CREATE TRIGGER deployment_changed AFTER UPDATE ON deployments
FOR EACH ROW WHEN (OLD.state IS DISTINCT FROM NEW.state OR OLD.detail IS DISTINCT FROM NEW.detail)
EXECUTE FUNCTION record_deployment_event();
