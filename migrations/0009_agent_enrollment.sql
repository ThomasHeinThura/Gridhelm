CREATE TABLE agent_join_tokens (
    token_hash bytea PRIMARY KEY CHECK(octet_length(token_hash)=32),
    node text NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE TABLE agent_certificates (
    node text PRIMARY KEY,
    fingerprint bytea NOT NULL CHECK(octet_length(fingerprint)=32)
);
