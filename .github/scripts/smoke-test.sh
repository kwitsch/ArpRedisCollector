#!/usr/bin/env bash
# Runs an image as it is shipped in a small Docker network and checks what it collects: smoke-test.sh <image>
set -euo pipefail

image=$1
network=smoke-test
subnet=172.30.99.0/28
redis_ip=172.30.99.3
redis_mac=02:00:00:00:00:03
host_ip=172.30.99.4
host_mac=02:00:00:00:00:0a

cleanup() {
  local rc=$?
  if [ "$rc" -ne 0 ]; then docker logs service || true; fi
  docker rm -f service redis host > /dev/null 2>&1 || true
  docker network rm "$network" > /dev/null 2>&1 || true
  exit "$rc"
}
trap cleanup EXIT

fail() {
  echo "::error::$*"
  exit 1
}

redis() {
  docker exec redis redis-cli "$@" 2> /dev/null || true
}

# start [docker run options]
start() {
  docker rm -f service > /dev/null 2>&1 || true
  docker run -d --name service --network "$network" --ip 172.30.99.5 --mac-address 02:00:00:00:00:05 \
    -e "ARC_REDIS_ADDRESS=$redis_ip:6379" -e ARC_REDIS_ATTEMPTS=30 -e "ARC_ARP_SUBNET_1=$subnet" \
    "$@" "$image" > /dev/null
}

# expect <key> <value>: waits for the entry
expect() {
  local got
  for _ in $(seq 30); do
    got=$(redis get "$1")
    if [ "$got" = "$2" ]; then return; fi
    sleep 1
  done
  fail "$1: got '$got', want '$2'"
}

docker network create --subnet "$subnet" "$network" > /dev/null

echo "Start before Redis with the default capabilities, then collect all hosts"
start -e ARC_VERBOSE=True
sleep 2
docker run -d --name host --network "$network" --ip "$host_ip" --mac-address "$host_mac" redis:8-alpine > /dev/null
docker run -d --name redis --network "$network" --ip "$redis_ip" --mac-address "$redis_mac" redis:8-alpine > /dev/null
expect "$redis_mac" "$redis_ip"
expect "$host_mac" "$host_ip"
expect 02:00:00:00:00:05 172.30.99.5
ttl=$(redis ttl "$host_mac")
if [ "$ttl" -le 2900 ] || [ "$ttl" -gt 3000 ]; then fail "TTL is $ttl, want about 3000"; fi

echo "Stop on SIGTERM"
docker stop -t 10 service > /dev/null
code=$(docker inspect --format '{{.State.ExitCode}}' service)
[ "$code" = 0 ] || fail "exit code $code after SIGTERM"

echo "CAP_NET_RAW is the only capability it needs"
redis flushall > /dev/null
start --cap-drop ALL --cap-add NET_RAW -e ARC_ARP_STATICTABLE=true
expect "$host_mac" "$host_ip"
[ "$(redis ttl "$host_mac")" = -1 ] || fail "entry of a static table expires"

echo "Without it the collector stops"
start --cap-drop ALL
code=$(timeout 30 docker wait service) || fail "still running without CAP_NET_RAW"
[ "$code" = 3 ] || fail "exit code $code without CAP_NET_RAW, want 3"
