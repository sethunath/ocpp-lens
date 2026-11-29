#!/usr/bin/env bash
# Builds the image and checks it end to end on the bundled samples: health, login, API.
set -euo pipefail
cd "$(dirname "$0")/.."

IMAGE=${IMAGE:-ocpp-lens:dev}
PORT=${PORT:-18080}
NAME=ocpp-lens-smoke
JAR=$(mktemp)
trap 'docker rm -f "$NAME" >/dev/null 2>&1 || true; rm -f "$JAR"' EXIT

docker build -q -t "$IMAGE" . >/dev/null
HASH=$(echo -n smoke-pass | docker run --rm -i "$IMAGE" hash-password)
docker rm -f "$NAME" >/dev/null 2>&1 || true
docker run -d --name "$NAME" -p "127.0.0.1:$PORT:8080" \
  -v "$PWD/testdata/samples:/samples:ro" \
  -e ADMIN_USER=smoke -e ADMIN_PASSWORD_HASH="$HASH" -e MASK_IDTAGS=true \
  "$IMAGE" --data /samples >/dev/null

base="http://127.0.0.1:$PORT"
for _ in $(seq 1 30); do curl -sf "$base/healthz" >/dev/null && break; sleep 0.5; done

fail() { echo "smoke: FAIL: $*" >&2; docker logs "$NAME" >&2 || true; exit 1; }
[ "$(curl -s "$base/healthz")" = ok ] || fail "healthz"
[ "$(curl -s -o /dev/null -w '%{http_code}' "$base/api/stations")" = 401 ] || fail "API open without login"
code=$(curl -s -o /dev/null -w '%{http_code}' -c "$JAR" --data-urlencode user=smoke --data-urlencode password=smoke-pass --data-urlencode next=/ "$base/login")
[ "$code" = 303 ] || fail "login returned $code"
n=$(curl -sf -b "$JAR" "$base/api/stations" | grep -o '"id"' | wc -l | tr -d ' ')
[ "$n" = 5 ] || fail "expected 5 stations, got $n"
curl -sf -b "$JAR" "$base/api/status" | grep -q '"masked":true' || fail "masking not on"
if docker logs "$NAME" 2>&1 | grep -q smoke-pass; then fail "password in logs"; fi
echo "smoke: ok"
