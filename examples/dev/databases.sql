-- Invoked by the PostgreSQL image on first boot, and by make dev-up for existing volumes.
\set ON_ERROR_STOP on
\getenv control_password APP_DB_PASSWORD
\getenv gateway_password M2_DB_PASSWORD
\getenv tracking_password MLFLOW_DB_PASSWORD
\getenv identity_password KEYCLOAK_DB_PASSWORD

SELECT format('CREATE ROLE %I LOGIN PASSWORD %L', app, secret)
FROM (VALUES ('gridhelm_app', :'control_password'), ('gateway', :'gateway_password'),
             ('mlflow', :'tracking_password'), ('keycloak', :'identity_password')) AS apps(app,secret)
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = app)
\gexec

SELECT format('CREATE DATABASE %I OWNER %I', app, app)
FROM (VALUES ('gateway'), ('mlflow'), ('keycloak')) AS apps(app)
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = app)
\gexec

ALTER DATABASE gridhelm OWNER TO gridhelm_app;
REVOKE ALL ON DATABASE gridhelm, gateway, mlflow, keycloak FROM PUBLIC;
-- Transfer earlier control-plane objects created with the local bootstrap account.
SELECT format('ALTER TABLE public.%I OWNER TO gridhelm_app', tablename)
FROM pg_tables WHERE schemaname='public' AND tableowner=current_user
\gexec
