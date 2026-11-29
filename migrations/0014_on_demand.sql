ALTER TABLE deployments
    ADD COLUMN mode text NOT NULL DEFAULT 'always' CHECK (mode IN ('always','on-demand')),
    ADD COLUMN idle_seconds integer NOT NULL DEFAULT 300 CHECK (idle_seconds BETWEEN 15 AND 86400),
    ADD COLUMN queue_limit integer NOT NULL DEFAULT 8 CHECK (queue_limit BETWEEN 1 AND 64),
    ADD COLUMN startup_seconds integer NOT NULL DEFAULT 300 CHECK (startup_seconds BETWEEN 5 AND 600),
    ADD COLUMN active boolean NOT NULL DEFAULT true,
    ADD COLUMN generation bigint NOT NULL DEFAULT 0 CHECK (generation>=0),
    ADD COLUMN activation_key text NOT NULL DEFAULT '';
ALTER TABLE docker_workers
    ADD COLUMN activation_endpoint text NOT NULL DEFAULT '',
    ADD COLUMN proxy_endpoint text NOT NULL DEFAULT '';
