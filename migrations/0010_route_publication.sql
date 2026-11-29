ALTER TABLE local_routes
    ADD COLUMN publication boolean NOT NULL DEFAULT false,
    ADD COLUMN verified_id uuid REFERENCES deployments,
    ADD COLUMN candidate_id uuid,
    ADD COLUMN reverting boolean NOT NULL DEFAULT false;
CREATE TABLE route_revisions (
    sequence bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    provider_id uuid NOT NULL,
    alias text NOT NULL,
    previous_id uuid REFERENCES deployments,
    deployment_id uuid REFERENCES deployments,
    verified_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
