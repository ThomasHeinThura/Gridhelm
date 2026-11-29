CREATE TABLE local_routes (
    alias text PRIMARY KEY,
    provider_id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    deployment_id uuid NOT NULL REFERENCES deployments(id),
    removing boolean NOT NULL DEFAULT false,
    state text NOT NULL DEFAULT 'pending',
    detail text NOT NULL DEFAULT '',
    next_check timestamptz NOT NULL DEFAULT now()
);
