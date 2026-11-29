BEGIN;
INSERT INTO portal_roles (issuer, subject, role) VALUES
 ('http://127.0.0.1:18085/realms/gridhelm', 'aa200000-0000-4000-8000-000000000001', 'operator'),
 ('http://127.0.0.1:18085/realms/gridhelm', 'aa200000-0000-4000-8000-000000000002', 'viewer')
ON CONFLICT (issuer, subject) DO UPDATE SET role = excluded.role;
INSERT INTO projects (name) VALUES ('alpha') ON CONFLICT DO NOTHING;
INSERT INTO project_memberships (project, issuer, subject, role)
SELECT 'alpha', issuer, subject, CASE role WHEN 'operator' THEN 'manager' ELSE 'viewer' END
FROM portal_roles WHERE issuer = 'http://127.0.0.1:18085/realms/gridhelm'
AND subject IN ('aa200000-0000-4000-8000-000000000001','aa200000-0000-4000-8000-000000000002')
ON CONFLICT (project, issuer, subject) DO UPDATE SET role = excluded.role;
COMMIT;
