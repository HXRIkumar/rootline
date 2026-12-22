#!/usr/bin/env bash
# Tests the operator and its permissions against a real Kubernetes API server. Needs no cluster.
set -euo pipefail
cd "$(dirname "$0")/.."
KUBEBUILDER_ASSETS="$(go run sigs.k8s.io/controller-runtime/tools/setup-envtest@release-0.25 use 1.35 -p path)"
export KUBEBUILDER_ASSETS
go test -race -count=1 "$@" ./internal/operator
