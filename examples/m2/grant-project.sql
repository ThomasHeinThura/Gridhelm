-- Run as the installation administrator with psql -v ON_ERROR_STOP=1
-- and project, issuer, subject, role and alias variables.
BEGIN;
INSERT INTO projects(name) VALUES (:'project') ON CONFLICT DO NOTHING;
INSERT INTO project_memberships(project,issuer,subject,role)
VALUES (:'project',:'issuer',:'subject',:'role')
ON CONFLICT(project,issuer,subject) DO UPDATE SET role=excluded.role;
INSERT INTO project_routes(project,provider_id)
VALUES (:'project',(SELECT provider_id FROM local_routes WHERE alias=:'alias' AND state='published' AND NOT removing FOR SHARE))
ON CONFLICT DO NOTHING;
COMMIT;
