CREATE TABLE dataset_versions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project text NOT NULL REFERENCES projects(name),
    name text NOT NULL CHECK (name ~ '^[a-z][a-z0-9-]{0,62}$'),
    idempotency_key text NOT NULL,
    request_digest bytea NOT NULL CHECK (octet_length(request_digest) = 32),
    splits jsonb NOT NULL,
    site text NOT NULL DEFAULT 'local' CHECK (site = 'local'),
    issuer text NOT NULL,
    creator text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(project,idempotency_key)
);
CREATE INDEX dataset_versions_project_created ON dataset_versions(project,created_at DESC,id DESC);
