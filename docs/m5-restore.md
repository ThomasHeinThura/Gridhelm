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
- To verify a cancelled job, record its ID as `checkpoint_job` in
  `fixture.json`. Copy the managed checkpoint into
  `checkpoints/ATTEMPT_ID/checkpoint.safetensors` and include its dataset
  version in the Gridhelm artifact root.

The check verifies all three dataset files, both copies of the adapter,
the exact registry version and source, the held-out report reference, three
route revisions, the current gateway mapping and the stored trace-to-deployment
links. It also checks the two local Keycloak test identities and every restored
database connection grant. It starts a disposable instance of the local
MLflow image with the restored database and a read-only artifact mount and
retrieves the registry version, traces and both adapter files over its loopback
API. The archive has fixture database contents and should remain private.

For an archive containing a cancelled job, the check verifies the restored
checkpoint file and its associated training split against the digests
recorded by the owning worker. A separate offline trainer resumed the
captured checkpoint at step 3 and matched all losses and both adapter hashes
from an uninterrupted run. A disposable Gridhelm server connected to the
restored Gridhelm database and artifact root returned the candidate and held-out
split through the OIDC project CLI. Another project received HTTP 403.
That API verification used the existing development Keycloak issuer. The full
M5.9 gate still needs inference and cross-project traffic denial with all
restored services connected.
