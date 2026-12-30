#!/usr/bin/env bash
# One-shot deployment: build/load images, install the cross-namespace Helm
# chart on master1 and print verification commands.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")" && pwd)"
KEY="${KEY:-/Users/gus/git/21/ops/tke-docker/init/tke-秘钥/ali/_ack-self-build.pem}"
MASTER="${MASTER:-8.217.82.91}"
RELEASE="${RELEASE:-network-probe}"

"$ROOT/build-images.sh"

ssh_opts=(-i "$KEY" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 -o BatchMode=yes)
scp_opts=(-i "$KEY" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null)
ssh "${ssh_opts[@]}" "root@$MASTER" 'rm -rf /tmp/network-probe-chart'
scp "${scp_opts[@]}" -r "$ROOT/chart" "root@$MASTER:/tmp/network-probe-chart" >/dev/null
ssh "${ssh_opts[@]}" "root@$MASTER" '
  set -e
  helm uninstall '"$RELEASE"' >/dev/null 2>&1 || true
  for ns in probe-redis probe-backend probe-frontend probe-client; do
    kubectl wait --for=delete namespace/$ns --timeout=60s >/dev/null 2>&1 || true
  done
  helm upgrade --install '"$RELEASE"' /tmp/network-probe-chart --wait --timeout 3m
  echo "=== probe resources ==="
  kubectl get pods -A -o wide | grep probe-
  echo "=== frontend service ==="
  kubectl -n probe-frontend get svc frontend
  echo "=== curl via NodePort ==="
  curl -sS http://127.0.0.1:30080/api/value; echo
  echo "=== in-cluster client logs ==="
  kubectl -n probe-client logs deploy/network-probe-client --tail=8
'
echo "DEPLOY_OK release=$RELEASE master=$MASTER"
