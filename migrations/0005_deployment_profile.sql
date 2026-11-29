ALTER TABLE docker_workers ADD COLUMN profile_revision text NOT NULL DEFAULT '';
ALTER TABLE deployments ADD COLUMN profile_revision text NOT NULL DEFAULT
    'ollama/ollama@sha256:f478761c18fea69b1624e095bce0f8aab06825d09ccabcd0f88828db0df185ce/7df6b6e09427a769808717c0a93cadc4ae99ed4eb8bf5ca557c90846becea435/cpu-v1';
ALTER TABLE deployments ALTER COLUMN profile_revision DROP DEFAULT;
