#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

compose_file="$script_dir/../deploy/compose.yaml"
compose_project="paperstacks-db-smoke-$(openssl rand -hex 8)"
secrets_dir="$script_dir/../secrets"
compose_cmd=()
compose_args=()
compose_started=false

on_exit() {
  status=$?
  if [ "$status" -ne 0 ] && [ "$compose_started" = true ]; then
    echo "Postgres init smoke test failed; container logs follow:" >&2
    "${compose_cmd[@]}" "${compose_args[@]}" logs db >&2 || true
  fi
  if [ "$compose_started" = true ]; then
    "${compose_cmd[@]}" "${compose_args[@]}" down --volumes --remove-orphans >/dev/null 2>&1 || true
  fi
  rm -rf "$backup_dir"
  exit "$status"
}
backup_dir="$(mktemp -d)"
trap on_exit EXIT

select_compose_command() {
  if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    compose_cmd=(docker compose)
  elif command -v podman >/dev/null 2>&1 && podman compose version >/dev/null 2>&1; then
    compose_cmd=(podman compose)
  else
    echo "docker compose or podman compose is required for the DB init smoke test" >&2
    exit 1
  fi
}

wait_for_postgres() {
  for _ in {1..180}; do
    if "${compose_cmd[@]}" "${compose_args[@]}" exec -T db pg_isready -h 127.0.0.1 -U postgres -d postgres >/dev/null 2>&1; then
      return 0
    fi

    if [ -z "$("${compose_cmd[@]}" "${compose_args[@]}" ps --status running -q db)" ]; then
      echo "Postgres container exited before becoming ready" >&2
      return 1
    fi

    sleep 1
  done

  echo "Timed out waiting for Postgres to become ready" >&2
  return 1
}

psql_as() {
  local user="$1"
  local password="$2"
  local database="$3"
  shift 3

  "${compose_cmd[@]}" "${compose_args[@]}" exec -T \
    -e PGPASSWORD="$password" \
    db \
    psql \
    -h 127.0.0.1 \
    -U "$user" \
    -d "$database" \
    -v ON_ERROR_STOP=1 \
    -X \
    "$@"
}

select_compose_command
# Expose only this disposable database on a random loopback port.
printf 'services:\n  db:\n    ports: ["127.0.0.1::5432"]\n' >"$backup_dir/ports.yaml"
compose_args=(--project-name "$compose_project" --file "$compose_file" --file "$backup_dir/ports.yaml")

make -s -C "$script_dir/.." secrets
super_password="$(<"$secrets_dir/db_super_password.txt")"
app_rw_password="$(<"$secrets_dir/db_app_rw_password.txt")"
app_ro_password="$(<"$secrets_dir/db_app_ro_password.txt")"

compose_started=true
"${compose_cmd[@]}" "${compose_args[@]}" up -d --no-deps db >/dev/null

wait_for_postgres

psql_as postgres "$super_password" postgres -c \
  "DO \$\$
   BEGIN
     IF NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = 'paperstacks') THEN
       RAISE EXCEPTION 'database paperstacks was not created';
     END IF;

     IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'app_owner' AND NOT rolcanlogin) THEN
       RAISE EXCEPTION 'role app_owner was not created as NOLOGIN';
     END IF;

     IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'app_rw' AND rolcanlogin) THEN
       RAISE EXCEPTION 'login role app_rw was not created';
     END IF;

     IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'app_ro' AND rolcanlogin) THEN
       RAISE EXCEPTION 'login role app_ro was not created';
     END IF;
   END
   \$\$;"

psql_as postgres "$super_password" paperstacks -c \
  "DO \$\$
   DECLARE
     expected_table text;
   BEGIN
     FOREACH expected_table IN ARRAY ARRAY[
       'public.affiliation',
       'public.author',
       'public.paper',
       'public.paper_author',
       'public.metadata'
     ] LOOP
       IF to_regclass(expected_table) IS NULL THEN
         RAISE EXCEPTION 'missing table %', expected_table;
       END IF;
     END LOOP;

     IF to_regtype('public.paper_type') IS NULL THEN
       RAISE EXCEPTION 'missing enum public.paper_type';
     END IF;

     IF to_regtype('public.publication_status') IS NULL THEN
       RAISE EXCEPTION 'missing enum public.publication_status';
     END IF;

     IF EXISTS (
       SELECT 1
       FROM pg_tables
       WHERE schemaname = 'public'
         AND tablename IN ('affiliation', 'author', 'paper', 'paper_author', 'metadata')
         AND tableowner <> 'app_owner'
     ) THEN
       RAISE EXCEPTION 'one or more application tables are not owned by app_owner';
     END IF;
   END
   \$\$;"

psql_as app_rw "$app_rw_password" paperstacks -c \
  "INSERT INTO public.affiliation (name) VALUES ('Smoke Test Lab');
   UPDATE public.affiliation SET name = 'Smoke Test Lab Updated' WHERE name = 'Smoke Test Lab';
   SELECT key FROM public.affiliation WHERE name = 'Smoke Test Lab Updated';"

psql_as app_ro "$app_ro_password" paperstacks -c \
  "SELECT key, name FROM public.affiliation WHERE name = 'Smoke Test Lab Updated';"

if psql_as app_ro "$app_ro_password" paperstacks -c \
  "INSERT INTO public.affiliation (name) VALUES ('Read Only Should Fail');" >/dev/null 2>&1; then
  echo "app_ro unexpectedly has INSERT privileges" >&2
  exit 1
fi

# Exercise both host commands against only this disposable Compose project.
run_backup_target() {
  make -C "$script_dir/.." COMPOSE_PROJECT_NAME="$compose_project" \
    COMPOSE_CMD="${compose_cmd[*]}" BACKUP_DIR="$backup_dir" "$@"
}
expired_archive="$backup_dir/paperstacks-2000-01-01-000000Z.dump"
touch -t 200001010000 "$expired_archive"
run_backup_target db-backup
if [ -e "$expired_archive" ]; then
  echo "Backup retention failed to remove $expired_archive" >&2
  exit 1
fi
archives=("$backup_dir"/*.dump)
test "${#archives[@]}" -eq 1
archive="${archives[0]}"
psql_as app_rw "$app_rw_password" paperstacks -c \
  "UPDATE public.affiliation SET name = 'Changed after dump';"
# Lose the end of the data stream after the archive catalog.
head -c "$(( $(wc -c < "$archive") - 100 ))" "$archive" > "$backup_dir/truncated"
if run_backup_target db-restore BACKUP="$backup_dir/truncated" 2>"$backup_dir/error"; then
  echo "Restore unexpectedly accepted a truncated dump" >&2
  exit 1
fi
test "$(psql_as app_ro "$app_ro_password" paperstacks -Atc \
  "SELECT count(*) FROM public.affiliation WHERE name = 'Changed after dump'")" = 1
run_backup_target db-restore BACKUP="$archive"
test "$(psql_as app_ro "$app_ro_password" paperstacks -Atc \
  "SELECT count(*) FROM public.affiliation WHERE name = 'Smoke Test Lab Updated'")" = 1

psql_as app_rw "$app_rw_password" paperstacks -c \
  "DELETE FROM public.affiliation WHERE name = 'Smoke Test Lab Updated';"

# Stream the assertion-based SQL tests into the fresh database. ON_ERROR_STOP
# and set -e propagate any SQL failure to make and the CI job.
for sql_test in "$script_dir"/test/*_test.sql; do
  echo "Running SQL test: $(basename "$sql_test")"
  psql_as postgres "$super_password" paperstacks -f - <"$sql_test"
done

address="$("${compose_cmd[@]}" "${compose_args[@]}" port db 5432)"
(
  cd "$script_dir/../backend"
  CLEANUP_TEST_DATABASE_URL="postgres://app_rw@$address/paperstacks?sslmode=disable" \
    PGPASSWORD="$app_rw_password" go test -count=1 ./cmd/cleanup
)

echo "DB init smoke test passed"
