#!/bin/sh
set -eu

: "${BACKUP:?Set BACKUP to a trusted Paperstacks dump}"
test -f "$BACKUP" || { echo "Missing archive: $BACKUP" >&2; exit 1; }

"$@" exec -T db pg_restore -U postgres -d paperstacks \
  --format=custom --clean --if-exists --single-transaction < "$BACKUP"
echo "Restored $BACKUP"
