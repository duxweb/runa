#!/usr/bin/env bash
# Run three RabbitMQ 4.4.1 nodes and the failover test in one offline guest.
set -euo pipefail
umask 077
cd "$(dirname "$0")"
[[ $(uname -s) == Darwin && $(uname -m) == arm64 ]] || { echo "Apple silicon is required" >&2; exit 1; }
container system status >/dev/null
image=docker.io/library/rabbitmq@sha256:c92b338bd0ca80a8a8af2544fbeeeea09cf250bfc7c572b1d4e50b71c5b2c285
stage=$(mktemp -d)
name="runa-quorum-$(basename "$stage" | tr '[:upper:]' '[:lower:]' | tr -cd '[:alnum:]')"
active=false
cleanup() {
    if [[ $active == true ]]; then
        container delete --force "$name" >/dev/null 2>&1 || true
    fi
    rm -rf "$stage"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
GOWORK=off GOOS=linux GOARCH=arm64 GOMAXPROCS=1 CGO_ENABLED=0 \
    go test -mod=readonly -p 1 -trimpath -tags rabbitmqintegration -c -o "$stage/quorum.test" .
chmod 755 "$stage"
chmod 555 "$stage/quorum.test"
active=true
container run --rm --name "$name" --platform linux/arm64 --progress none \
    --network none --no-dns --cpus 1 --memory 1152M --user rabbitmq --read-only --tmpfs /tmp \
    --mount "type=bind,source=$stage,target=/check,readonly" --env GOMAXPROCS=1 \
    --entrypoint /bin/sh "$image" -ec '
        test "$(id -u)" != 0
        test "$(ls /sys/class/net)" = lo
        test "$(cat /sys/fs/cgroup/cpu.max)" = "100000 100000"
        echo "RabbitMQ $RABBITMQ_VERSION on $(uname -m), loopback only, one CPU"
        /check/quorum.test -test.v -test.run "^TestQuorumFailover$" -test.count=1 -test.timeout=8m
        grep -q "^oom_kill 0$" /sys/fs/cgroup/memory.events
    '
active=false
