# DB

## Run

Run `docker compose -f deploy/compose.yaml up -d db` from the repository root to
start the database. For a backend running on the host, use `compose.local.yaml`
to publish PostgreSQL on localhost port 5432:

```sh
docker compose -f deploy/compose.yaml -f compose.local.yaml up -d db
```

To reinitialize a disposable local database after changing the init scripts,
remove its volumes with `docker compose -f deploy/compose.yaml down -v` and
start the database again.

## Backend connection

Set `DATABASE_URL` with the `app_rw` user and omit the password. The server,
crawler, and Crossref sync read the password from `/secrets/db_app_rw_password.txt`
by default. When running directly from `backend/`, point
`DATABASE_PASSWORD_FILE` to the file created by `make secrets` at the repository
root:

```sh
export DATABASE_URL='postgres://app_rw@localhost:5432/paperstacks?sslmode=disable'
export DATABASE_PASSWORD_FILE='../secrets/db_app_rw_password.txt'
```

If `DATABASE_URL` is unset, the server uses in-memory repositories.

## Paper ownership

Each paper has one required `owner_external_id` referencing `app_user.external_id`.
Direct creation uses the signed-in user. Stack imports assign new papers to the
stack owner. Automated tasks, including the crawler and Crossref sync, use
the seeded `system` account via `userDomain.SystemUser()`.
DOIs are unique per owner, including soft-deleted papers until cleanup. Each
user imports an independent copy. Stack membership requires the same owner
on both records. Crossref sync updates only system-owned copies. Owner ID changes
cascade, and an owner cannot be deleted while referenced, including by
soft-deleted papers.

The API looks up a DOI within the signed-in user's papers. Search and lookup
by UUID remain public. Only the owner can change metadata, delete a paper,
manage attachments or generate extracted text. Signed-in users can still
read existing files. The system account cannot sign in.

## Paper and stack record metadata

`002_init_database.sql` adds operational metadata directly to `paper` and
`stack`. It is separate from bibliographic `public.metadata` / `domain.Metadata`.

| Field | Type | Meaning |
| --- | --- | --- |
| `created_at` | `timestamptz NOT NULL` | Creation of the database record |
| `updated_at` | `timestamptz NOT NULL` | Latest SQL statement updating the row (LastUpdate) |

PostgreSQL stores `timestamptz` as an absolute instant with microsecond precision;
the session timezone controls its display. It does not retain the original
timezone name or offset. Use ISO 8601 with an explicit offset when supplying
timestamps and UTC (`Z`) when serializing them to clients. Defaults use
`statement_timestamp()`, so all rows written by a statement share one instant.
Unlike `now()`, this advances between statements within the same transaction.
These are statement times, not transaction commit times or publication dates.

On insertion both timestamps default to the statement start. On every row UPDATE,
a trigger overwrites `updated_at`, even for no-op updates and foreign-key actions.
Ordinary updates leave `created_at` intact; applications must not rewrite creation
metadata. Related-row changes (such as adding a `stack_paper` link) do not touch
the parent automatically: update the parent explicitly if that operation should
count as an edit. The init script creates this schema for a fresh database; it
does not migrate existing databases.

Other metadata considered: soft-deletion state belongs to issue #63; publication
and import-source dates already belong to bibliographic fields. An edit history,
deletion actor, and optimistic-lock version are deferred until their application
behavior is defined.

## Tests

Run `make db-init-smoke` from the repository root. It initializes a fresh database
and executes `db/test/*_test.sql` with SQL errors treated as failures, including
the metadata tests. The existing CI database job runs this target. Tests cover
timestamp defaults, updates, and timezone-independent instants. Each test rolls
back its data.
