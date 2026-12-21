#!/usr/bin/env bash
# Checks that every part of the test system works, not just that it is running.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1
export KUBECONFIG="${KUBECONFIG_ROOTLINE:-$PWD/data/kubeconfig}"
k() { kubectl --request-timeout=25s "$@"; }
get() { k get --raw "/api/v1/namespaces/observe/services/$1/proxy$2" 2>&1; }
out="$(mktemp -d)"; trap 'rm -rf "$out"' EXIT

expect() { # name, text that must appear, command...
  local name="$1" want="$2"; shift 2
  local got; got="$("$@" 2>&1)"
  if grep -q -- "$want" <<<"$got"; then echo "ok    $name" >"$out/$name"
  else echo "FAIL  $name: ${got:0:200}" >"$out/$name"; fi
}
# shellcheck disable=SC2016  # $b and $t belong to the shell inside the Kafka container
kafka_roundtrip() {
  k -n rootline exec deploy/kafka -- sh -c '
    cd /opt/kafka/bin; b="--bootstrap-server kafka.rootline:9092"; t=check-$$
    ./kafka-topics.sh $b --create --topic $t >/dev/null
    echo kafka-ok | ./kafka-console-producer.sh $b --topic $t
    ./kafka-console-consumer.sh $b --topic $t --from-beginning --max-messages 1 --timeout-ms 12000
    ./kafka-topics.sh $b --delete --topic $t'
}
not_ready() { k get pods -A --no-headers | awk '{split($3,a,"/"); if(a[1]!=a[2]) n++} END{print n+0}'; }
expect loki-has-shop-logs   frontend   get loki:3100 /loki/api/v1/label/app/values &
expect jaeger-names-shop    '"frontend".*"checkoutservice"\|"checkoutservice".*"frontend"' get jaeger:16686 /api/v3/services &
expect prometheus-has-shop  '"value"'  get prometheus-server:80 '/api/v1/query?query=container_memory_working_set_bytes%7Bnamespace%3D%22shop%22%7D' &
expect neo4j-answers        neo4j-ok   k -n rootline exec deploy/neo4j -- cypher-shell "RETURN 'neo4j-ok'" &
expect kafka-roundtrip      kafka-ok   kafka_roundtrip &
expect all-pods-ready       '^0$'      not_ready &
wait
cat "$out"/*
! grep -q FAIL "$out"/*
