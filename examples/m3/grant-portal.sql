-- Use the immutable sub claim and exact issuer from a verified ID token.
INSERT INTO portal_roles(issuer,subject,role)
VALUES (:'issuer',:'subject',:'role')
ON CONFLICT(issuer,subject) DO UPDATE SET role=excluded.role;
