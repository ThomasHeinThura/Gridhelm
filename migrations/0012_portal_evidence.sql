CREATE TABLE benchmark_runs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    deployment_id uuid NOT NULL REFERENCES deployments(id),
    finished_at timestamptz NOT NULL DEFAULT now(),
    result jsonb NOT NULL
);
CREATE INDEX benchmark_runs_deployment ON benchmark_runs(deployment_id,id DESC);
CREATE TABLE integration_checks (
    service text PRIMARY KEY,
    endpoint text NOT NULL,
    capability text NOT NULL,
    verified_at timestamptz NOT NULL DEFAULT now()
);
