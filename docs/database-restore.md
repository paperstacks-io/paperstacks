# Database recovery

Run the commands below from the repository root.
Use the same PostgreSQL major version as the backup. The current deployment
uses PostgreSQL 19. A physical PostgreSQL 18 backup requires a PostgreSQL 18
restore environment; restoring it does not upgrade the database.

## Run a restore

```sh
make db-restore BACKUP=2026-12-14_T120000Z-full
```

| Argument | Meaning |
| --- | --- |
| `db-restore` | Verify and prepare a backup in a separate Docker volume. |
| `BACKUP="full incremental-1 incremental-2"` | Select explicit backup directory names, from the full backup to the desired incremental state. |
| `BACKUP_DIR=/absolute/path` | Host directory containing the backups. Defaults to `./backups`, matching the backup commands. |
| `RESTORE_VOLUME=name` | Empty Docker volume for the recovered data. Defaults to `paperstacks_db_restore`. |

For example:

```sh
make db-restore BACKUP=2026-12-14_T120000Z-full \
  BACKUP_DIR=/srv/backups/paperstacks/postgres \
  RESTORE_VOLUME=paperstacks_restore_full
```

The backup directory is mounted read-only. The original database can remain
online while the selected backups are verified and prepared. The temporary
client container supplies the PostgreSQL tools; they do not need to be
installed on the host.

## Expected result: full restore

The command extracts `base.tar.gz` and `pg_wal.tar.gz`, checks the manifest
and required WAL, and prepares a complete data directory in the target volume:

```text
/restore/
└── data/
    ├── PG_VERSION
    ├── base/
    ├── global/
    └── pg_wal/
```

Success is reported as `Restore prepared and verified in /restore/data`.
The database and application have not been switched at this point.

## Expected result: incremental restore

Provide the full backup and every dependent incremental backup in order:

```sh
make db-restore \
  BACKUP="2026-12-14_T120000Z-full 2026-12-14_T130000Z-incremental 2026-12-14_T140000Z-incremental" \
  BACKUP_DIR=/srv/backups/paperstacks/postgres \
  RESTORE_VOLUME=paperstacks_restore_incremental
```

Each backup is extracted and verified before `pg_combinebackup` validates
and combines the chain. The result has the same layout as a full restore.
The suffix identifies the backup type; it does not replace dependency checks.

The scripts support the project's default tablespaces and gzip archives,
plus older plain-format backups. Additional tablespaces need explicit
restore mappings. Files stored outside PostgreSQL must be restored separately.

## Start and inspect the recovered database

Use the volume selected above:

```sh
export RESTORE_VOLUME=paperstacks_restore_full
docker compose -f deploy/compose.yaml --profile restore up -d --no-deps db-restored
docker compose -f deploy/compose.yaml logs --tail 50 db-restored
docker compose -f deploy/compose.yaml exec -T --user postgres db-restored \
  psql -X -v ON_ERROR_STOP=1 -U postgres -d paperstacks \
  -c 'SELECT count(*) FROM public.paper'
```

The `db-restored` service uses the private `paperstacks` network and publishes
no host port. It installs the required `pg_cron` extension and starts with
scheduled jobs disabled. Review jobs before enabling them again.

The standard database service retains its original data volume. Validate
expected records and the application credentials before accepting the restore.

## Switch the application

After accepting the recovered state, stop the app and the original database,
set the connection hostname to `db-restored`, and recreate the app:

```sh
docker compose -f deploy/compose.yaml stop paperstacks db
export DATABASE_URL='postgres://app_rw@db-restored:5432/paperstacks?sslmode=disable'
docker compose -f deploy/compose.yaml up -d --no-deps paperstacks
```

The application reads its password from the existing `db_app_rw_password`
secret. It must match the role password stored in the backup.

Persist `RESTORE_VOLUME` and `DATABASE_URL` in the deployment environment.
For later starts, explicitly start `db-restored` through the `restore`
profile and start the application with `--no-deps`. The app's normal
dependency still references `db`; a generic `up` would also start that service.

After switching, start a new backup chain with the recovered database:

```sh
make db-backup-full BACKUP_HOST=db-restored
make db-backup-incremental BACKUP_HOST=db-restored
```

## Failed restores and cleanup

Missing backups, incomplete chains and occupied target volumes cause an
error. A failed restore can leave working files in the target volume.
Use a new empty volume for another attempt.

The restore does not delete original database volumes or previous restore
volumes. Remove obsolete volumes manually after recovery has been accepted
and they are no longer required for rollback.
