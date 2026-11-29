CREATE TABLE docker_workers (
    node text PRIMARY KEY REFERENCES nodes(name),
    sampled_at timestamptz NOT NULL,
    available_memory bigint NOT NULL CHECK (available_memory >= 0),
    available_disk bigint NOT NULL CHECK (available_disk >= 0)
);
CREATE TABLE deployments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL UNIQUE,
    node text NOT NULL REFERENCES docker_workers(node),
    memory_bytes bigint NOT NULL CHECK (memory_bytes > 0),
    disk_bytes bigint NOT NULL CHECK (disk_bytes > 0),
    stopping boolean NOT NULL DEFAULT false,
    state text NOT NULL DEFAULT 'pending',
    detail text NOT NULL DEFAULT '',
    endpoint text NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX deployments_active_node ON deployments(node) WHERE state <> 'stopped';
