#!/usr/bin/env bash
# Puts rootline's services into the test cluster and connects this laptop to it.
set -euo pipefail
cd "$(dirname "$0")/.."
export KUBECONFIG="$PWD/data/kubeconfig"
CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o data/image/ ./cmd/intake ./cmd/correlator ./cmd/operator
# The same image as the Dockerfile makes, without downloading a compiler into Docker.
printf 'FROM scratch\nCOPY intake correlator operator /\nUSER 65532\n' | docker build -q -t rootline:dev -f - data/image >/dev/null
# Straight into the node's image store: "k3d image import" can report success and import nothing.
docker save rootline:dev | docker exec -i k3d-rootline-server-0 ctr -n k8s.io images import - >/dev/null
kubectl apply -f deploy/crds >/dev/null
kubectl wait --for=condition=Established --timeout=30s -f deploy/crds >/dev/null
kubectl apply -f deploy/rootline.yaml >/dev/null
kubectl -n rootline rollout restart deployment/intake deployment/correlator deployment/operator >/dev/null
kubectl -n rootline rollout status deployment/intake --timeout=90s
kubectl -n rootline rollout status deployment/correlator --timeout=90s
kubectl -n rootline rollout status deployment/operator --timeout=90s
