#!/usr/bin/env bash
# Install compose.yaml into ~/docker/files, make the loopback token and the
# s3mock folder if missing, pull, and (re)start. The tunnel starts too once
# deploy/cloudflare-setup.py has written its token. Safe to rerun.
#
#   deploy/up.sh            # run ghcr.io/mggarofalo/files:latest (or FILES_IMAGE from .env)
#   deploy/up.sh --build    # build this checkout as files:local and run that
set -euo pipefail
export PATH="/opt/homebrew/bin:$PATH"
repo=$(cd "$(dirname "$0")/.." && pwd)
DIR="${FILES_DIR:-$HOME/docker/files}"

pull=1
if [ "${1:-}" = --build ]; then
    export FILES_IMAGE=files:local
    docker build -q -t files:local "$repo" >/dev/null
    pull=0
fi
umask 077
mkdir -p "$DIR/secrets" "$DIR/s3mock"
if [ ! -s "$DIR/secrets/local-token" ]; then
    head -c 64 /dev/urandom | base64 | tr -d '/+=\n' | cut -c1-48 > "$DIR/secrets/local-token"
    echo "made $DIR/secrets/local-token"
fi
cp "$repo/deploy/compose.yaml" "$DIR/compose.yaml.new"
mv -f "$DIR/compose.yaml.new" "$DIR/compose.yaml"
cd "$DIR"
profiles=()
if [ -s secrets/cloudflared-token ]; then profiles=(--profile tunnel); fi
if [ "$pull" = 1 ]; then docker compose "${profiles[@]}" pull -q app; fi
docker compose "${profiles[@]}" up -d --remove-orphans --wait
docker compose "${profiles[@]}" ps
