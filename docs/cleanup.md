# Permanent cleanup

Run the one-shot command from the repository root with the deployed application
image and its existing database and S3 settings.

```sh
docker compose -f deploy/compose.yaml run --rm --no-deps paperstacks ./cleanup
```

The database must already be running. Use the same bucket as the server and
grant list and delete access under `papers/`. A different, empty bucket can
make cleanup appear successful while leaving the real objects behind.

The command uses one database cutoff per run. It removes papers and stacks
deleted more than 30 days ago. Each paper is locked while all current objects
under `papers/<uuid>/` are deleted. Historical object versions and files for
papers already missing from the database are outside this cleanup.

A paper failure leaves its database transaction uncommitted and the command
continues with other papers and stacks. Deleted objects cannot be rolled back.
Inspect errors on a nonzero exit and rerun after resolving the cause. An
already empty prefix is safe to retry.

## Upgrading an existing installation

Before replacing the old database container, connect as postgres to the
paperstacks database and inspect the registered jobs.

```sql
SELECT jobid, jobname, command FROM cron.job;
```

If other jobs depend on pg_cron, migrate them or retain the extension and
its container setup. For an installation with only the old cleanup job,
unschedule it and wait for any active run to finish before removing the
procedure and extension.

```sql
SELECT cron.unschedule('soft-delete-cleanup');
```

```sql
DROP PROCEDURE IF EXISTS public.cleanup_soft_deleted_entries();
DROP EXTENSION pg_cron;
```

Deploy the updated database configuration and application image. Fresh
installations need no migration.
