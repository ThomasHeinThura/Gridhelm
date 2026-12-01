# MacBook restore rehearsal

The M5.9 fixture check restores four archives into fresh databases on the
existing MacBook PostgreSQL instance. Every database has a separate
non-superuser owner with exclusive connection permission. The source databases
stay online. The check removes the databases and roles it creates when it exits.

Run this on the MacBook development stack after capturing the disposable
base, candidate and rollback fixture.

```sh
RESTORE_SEED=/path/to/private/promotion-archive make test-restore
```

Prepare the archive while the fixture alias and registered version still
exist. Keep a mode-0700 archive directory outside Git. Capture the following
items from the same fixture after verifying rollback.

- `gridhelm.dump` is a custom-format `pg_dump` restricted to the disposable
  `gridhelm_managed_<timestamp>_<pid>` schema.
- `gateway.dump`, `mlflow.dump` and `keycloak.dump` are custom-format dumps
  of the three MacBook development databases on the same PostgreSQL instance.
- `gridhelm-artifacts/` is the private Gridhelm artifact root for the fixture.
  `mlflow-artifacts/` preserves the original experiment, run and artifact tree
  for the passing attempt under the configured tracking volume.
- `fixture.json` records the `schema`, `job`, `provider`, `alias`, `base`,
  `candidate` and numeric-string `experiment` of the verified change. The job,
  provider and deployment IDs are the IDs returned by the normal project CLI.
- `base.trace.json`, `candidate.trace.json` and `rollback.trace.json` are the
  corresponding MLflow trace API responses.

The check verifies all three dataset files, both copies of the adapter,
the exact registry version and source, the held-out report reference, three
route revisions, the current gateway mapping and the stored trace-to-deployment
links. It also checks the two local Keycloak test identities and every restored
database connection grant. The archive has fixture database contents and
should remain private.

The full M5.9 gate still needs checkpoint recovery and an isolated serving
replay with restored service connections and cross-project traffic denial.
