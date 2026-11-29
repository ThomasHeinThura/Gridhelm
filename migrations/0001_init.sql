CREATE TABLE schema_migrations (
    version integer PRIMARY KEY,
    applied_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE nodes (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL UNIQUE,
    labels jsonb NOT NULL DEFAULT '{}'::jsonb,
    agent_version text NOT NULL,
    last_seen timestamptz NOT NULL,
    status text NOT NULL,
    memory_total bigint NOT NULL CHECK (memory_total > 0),
    memory_used bigint NOT NULL CHECK (memory_used BETWEEN 0 AND memory_total)
);

CREATE TABLE devices (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    node_id bigint NOT NULL REFERENCES nodes (id) ON DELETE CASCADE,
    hardware_id text NOT NULL,
    device_index integer NOT NULL CHECK (device_index >= 0),
    model text NOT NULL,
    memory_total bigint CHECK (memory_total >= 0),
    unified boolean,
    health text NOT NULL DEFAULT 'unknown',
    UNIQUE (node_id, hardware_id)
);

CREATE TABLE events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    object_type text NOT NULL,
    object_id bigint NOT NULL,
    type text NOT NULL,
    message text NOT NULL,
    at timestamptz NOT NULL DEFAULT now()
);
