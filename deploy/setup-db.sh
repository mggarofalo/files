#!/usr/bin/env bash
# Create the files database and role in the shared Postgres (~/docker/data) and
# put its URL in ~/docker/files/.env (0600). Prints no secret. Safe to rerun:
# an existing DATABASE_URL is left alone.
#
#   deploy/setup-db.sh
set -euo pipefail
export PATH="/opt/homebrew/bin:$PATH"
DIR="${FILES_DIR:-$HOME/docker/files}"
DATA="${FILES_DATA_DIR:-$HOME/docker/data}"
ENV_FILE="$DIR/.env"
umask 077
mkdir -p "$DIR"
touch "$ENV_FILE"
chmod 600 "$ENV_FILE"

if grep -q '^DATABASE_URL=' "$ENV_FILE"; then
    bash "$DATA/new-app-db.sh" files >/dev/null
    echo "DATABASE_URL already in $ENV_FILE"
    exit 0
fi
out=$(bash "$DATA/new-app-db.sh" files)
url=$(printf '%s\n' "$out" | sed -n 's|.*\(postgres://files:[^ ]*@postgres:5432/files\).*|\1|p' | head -1)
if [ -z "$url" ]; then
    echo "new-app-db.sh printed no URL: role files already existed, so its password is" >&2
    echo "unknown here. Put DATABASE_URL in $ENV_FILE by hand." >&2
    exit 1
fi
printf 'DATABASE_URL=%s\n' "$url" >> "$ENV_FILE"
echo "database and role ready; URL in $ENV_FILE"
