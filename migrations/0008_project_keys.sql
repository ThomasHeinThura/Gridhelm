CREATE TABLE projects (
    name text PRIMARY KEY CHECK (name ~ '^[a-z][a-z0-9-]{0,62}$')
);
CREATE TABLE project_memberships (
    project text NOT NULL REFERENCES projects,
    issuer text NOT NULL,
    subject text NOT NULL,
    role text NOT NULL CHECK (role IN ('manager','viewer')),
    PRIMARY KEY(project,issuer,subject)
);
CREATE TABLE project_routes (
    project text NOT NULL REFERENCES projects,
    provider_id uuid NOT NULL REFERENCES local_routes(provider_id),
    PRIMARY KEY(project,provider_id)
);
CREATE TABLE project_keys (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project text NOT NULL REFERENCES projects,
    name text NOT NULL,
    aliases text[] NOT NULL CHECK (cardinality(aliases)>0),
    issuer text NOT NULL,
    creator text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','active','revoked')),
    revoked_at timestamptz,
    revoked_by text,
    revoked_issuer text,
    UNIQUE(project,name)
);
