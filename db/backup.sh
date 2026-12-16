#!/bin/sh
set -eu
umask 077

mkdir -p "$BACKUP_DIR"
tmp=$(mktemp "$BACKUP_DIR/.paperstacks.XXXXXXXX")
trap 'rm -f "$tmp"' EXIT
archive="$BACKUP_DIR/paperstacks-$(date -u +%Y-%m-%d-%H%M%SZ).dump"

"$@" exec -T db pg_dump -U app_ro -d paperstacks --schema=public --format=custom >"$tmp"
# Read the entire archive, including compressed table data, before publishing.
"$@" exec -T db pg_restore --format=custom --file=/dev/null <"$tmp"
ln "$tmp" "$archive"
echo "Created $archive"

# Only expire this application's dumps after publishing a replacement.
find "$BACKUP_DIR" -maxdepth 1 -type f -name 'paperstacks-[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]-[0-9][0-9][0-9][0-9][0-9][0-9]Z.dump' -mtime +13 -delete
