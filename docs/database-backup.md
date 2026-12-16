# PostgreSQL backup and recovery

Run these commands from the repository root with the same Compose project
and environment as the deployment. The Make targets use the running
`db` container in [deploy/compose.yaml](../deploy/compose.yaml).
Docker Compose and Podman Compose are supported.

## Back up

```sh
make db-backup
make db-backup BACKUP_DIR=/mnt/offsite/paperstacks
```

Each run creates one independent, compressed custom-format archive such as
`backups/paperstacks-2026-12-16-020000Z.dump`. The UTC timestamp marks the
start of the dump. The database stays online. The default directory is local
to the checkout. Use a private, encrypted off-site filesystem with hard link
support for disaster recovery. The archive itself is unencrypted.

The script runs pg_dump as app_ro over the container's local socket. It dumps
the public schema, including application data, sequences, functions, ownership
and grants. Initialization supplies the database and roles.
Schedule [cleanup](cleanup.md) separately. Keep the matching deployment configuration and secrets
separately. External files, other schemas and other databases are excluded.

The script reads the archive through pg_restore before publishing it. After
success it deletes matching Paperstacks dumps at least 14 days old by file
modification time in the selected directory. Use a dedicated directory per
deployment. Old physical backup directories are left alone and cannot be
restored with db-restore.

## Restore

**Restore replaces application data.** Only use a trusted archive because
pg_restore runs as postgres. Prefer a fresh deployment of the matching
application version. For a new installation run `make secrets`, then
`docker compose -f deploy/compose.yaml up -d --wait db`. Initialization must
finish before restoring. Substitute `podman compose` if applicable.

For an existing deployment stop application writers and take a safety dump
before restoring. For example, with Docker Compose:

```sh
docker compose -f deploy/compose.yaml stop paperstacks
make db-backup BACKUP_DIR=./backups/before-restore
make db-restore BACKUP=/mnt/offsite/paperstacks/paperstacks-2026-12-16-020000Z.dump
docker compose -f deploy/compose.yaml exec db psql -U postgres -d paperstacks -c 'SELECT count(*) FROM public.paper'
```

Check the result against the expected data before starting the application
with `docker compose -f deploy/compose.yaml up -d paperstacks`. Restore drops
and recreates archived objects in a single transaction. An error rolls back
the changes. Extra objects or dependencies in a different schema version
may prevent cleanup. In that case use a fresh initialized deployment.

## Schedule and monitor

The example below assumes a Linux host using UTC, a mounted off-site volume,
and working cron mail delivery. Adapt the paths and mail recipient in the
deployment user's crontab. The mount check prevents silently saving to the
local disk if the volume is offline. The daily schedule allows up to 24 hours
of data loss between successful runs.

```cron
MAILTO=ops@example.org
0 2 * * * (mountpoint -q /mnt/offsite && make -s -C /srv/paperstacks db-backup BACKUP_DIR=/mnt/offsite/paperstacks) >/dev/null || echo "Paperstacks backup failed"
0 4 1 * * make -s -C /srv/paperstacks db-init-smoke >/dev/null || echo "Paperstacks restore test failed"
```

Monitor the age of the newest off-site dump independently to detect missed
runs. The smoke test uses a disposable database and synthetic data to check
retention, rollback on a truncated archive and a successful round trip.
Periodically restore an actual off-site archive into an isolated deployment
to verify the storage and recovery process.

## Transition from physical backups

After verifying the new workflow, disable the old scheduled commands.
Existing volumes retain the legacy replication login and pg_hba.conf rule.
If no longer used, disable the login with
`ALTER ROLE paperstacks_backup NOLOGIN NOREPLICATION;` as postgres.
New installations omit that role and its secret.
