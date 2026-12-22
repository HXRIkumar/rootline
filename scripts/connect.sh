#!/usr/bin/env bash
# Forwards the cluster's services to this laptop and serves live evidence. Ctrl-C ends both.
set -euo pipefail
cd "$(dirname "$0")/.."
export KUBECONFIG="$PWD/data/kubeconfig"
# The tool server gets an account of its own, which can read the shop and propose a fix, and nothing
# else. Your own access stays with you, for approving.
investigator="$PWD/data/investigator.kubeconfig"
(umask 077
  server="$(kubectl config view --minify --raw -o jsonpath='{.clusters[0].cluster.server}')"
  ca="$(kubectl config view --minify --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')"
  token="$(kubectl -n rootline create token investigator --duration=24h)"
  printf '{"apiVersion":"v1","kind":"Config","current-context":"i","contexts":[{"name":"i","context":{"cluster":"i","user":"i"}}],"clusters":[{"name":"i","cluster":{"server":"%s","certificate-authority-data":"%s"}}],"users":[{"name":"i","user":{"token":"%s"}}]}' \
    "$server" "$ca" "$token" > "$investigator")
trap 'kill $(jobs -p) 2>/dev/null' EXIT
forward() { # keeps the connection open, because port-forward ends when a pod restarts
  while true; do kubectl -n "$1" port-forward "svc/$2" "$3" >/dev/null 2>&1 || true; sleep 1; done
}
forward observe prometheus-server 19090:80 &
forward observe loki 13100:3100 &
forward observe jaeger 16686:16686 &
forward rootline kafka 19092:19092 &
sleep 3
go run ./cmd/toolserver -live -incidents data/live -grpc 127.0.0.1:7170 -mcp 127.0.0.1:7171 -kubeconfig "$investigator" \
  -prometheus http://localhost:19090 -loki http://localhost:13100 -jaeger http://localhost:16686 -brokers localhost:19092
