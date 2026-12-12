#!/usr/bin/env bash
# Run fault tests against disposable infrastructure without opening a TCP port.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v redis-server >/dev/null || { echo "redis-server is required" >&2; exit 1; }
tmp=$(mktemp -d /tmp/runa-redis.XXXXXXXX)
pid=
cleanup() {
    if [[ -n "$pid" ]]; then
        kill -TERM "$pid" 2>/dev/null || true
        wait "$pid" || true
    fi
    rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
export RUNA_REDIS_TEST_SOCKET="$tmp/redis.sock"
redis-server --port 0 --unixsocket "$RUNA_REDIS_TEST_SOCKET" --unixsocketperm 700 \
    --dir "$tmp" --save "" --appendonly no --daemonize no >"$tmp/redis.log" 2>&1 &
pid=$!
for ((i=0;i<100;i++)); do
    [[ -S "$RUNA_REDIS_TEST_SOCKET" ]] && break
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.05
done
[[ -S "$RUNA_REDIS_TEST_SOCKET" ]] || { cat "$tmp/redis.log" >&2; exit 1; }
go test -race -count=1 -timeout=120s ./rate/redis/... ./lock/redis/... ./queue/redis/... ./queue/amqp/... ./ai/uistream/... ./ai/model/openai/...
