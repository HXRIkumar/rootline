#!/usr/bin/env bash
# Brings up the test system on k3d. Safe to run again: it updates what is already there.
set -euo pipefail
cd "$(dirname "$0")/.."
BOUTIQUE=v0.10.7
mkdir -p data
if ! k3d cluster list rootline >/dev/null 2>&1; then
  k3d cluster create rootline --servers 1 --agents 0 --no-lb \
    --k3s-arg "--disable=traefik@server:0" --kubeconfig-update-default=false
else
  k3d cluster start rootline
fi
(umask 077; k3d kubeconfig get rootline > data/kubeconfig)   # your default kubeconfig is left alone
export KUBECONFIG="$PWD/data/kubeconfig"

for ns in shop observe chaos-mesh rootline; do
  kubectl create namespace "$ns" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
done

# The shop. Two fixes to the defaults: tracing on with proper names, and enough memory for the cart
# (at 128 MB it is killed for running out of memory, which would look like a second fault in every test).
curl -fsS "https://raw.githubusercontent.com/GoogleCloudPlatform/microservices-demo/$BOUTIQUE/release/kubernetes-manifests.yaml" |
  kubectl -n shop apply -f - >/dev/null
for s in frontend checkoutservice productcatalogservice currencyservice paymentservice emailservice recommendationservice; do
  kubectl -n shop set env "deployment/$s" ENABLE_TRACING=1 COLLECTOR_SERVICE_ADDR=jaeger.observe:4317 "OTEL_SERVICE_NAME=$s" >/dev/null
done
kubectl -n shop set resources deployment/cartservice --requests=memory=128Mi --limits=memory=256Mi >/dev/null
kubectl -n shop set env deployment/loadgenerator USERS=5 RATE=1 >/dev/null   # gentle enough for a laptop
# The default health checks give up after one second, so a busy laptop would restart healthy services.
probe='{"timeoutSeconds":8,"failureThreshold":6}'
for s in adservice cartservice checkoutservice currencyservice emailservice frontend paymentservice \
  productcatalogservice recommendationservice shippingservice; do
  kubectl -n shop patch "deployment/$s" --type=strategic -p \
    "{\"spec\":{\"template\":{\"spec\":{\"containers\":[{\"name\":\"server\",\"livenessProbe\":$probe,\"readinessProbe\":$probe}]}}}}" >/dev/null
done

kubectl apply -f deploy/platform/telemetry.yaml -f deploy/platform/jaeger.yaml -f deploy/platform/data.yaml >/dev/null
helm upgrade --install prometheus prometheus --repo https://prometheus-community.github.io/helm-charts \
  --version 31.3.1 -n observe -f deploy/platform/prometheus-values.yaml >/dev/null &
helm upgrade --install chaos-mesh chaos-mesh --repo https://charts.chaos-mesh.org \
  --version 2.8.10 -n chaos-mesh -f deploy/platform/chaos-values.yaml >/dev/null &
wait %1 && wait %2
echo "Applied. The first start downloads images and takes a few minutes; then run scripts/platform-check.sh"
