#!/usr/bin/env bash
# Build static Go probe binaries, pack them as OCI archives and load into
# containerd on all cluster nodes (no Docker daemon / registry required).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")" && pwd)"
GO="${GO:-/usr/local/go/bin/go}"
KEY="${KEY:-/Users/gus/git/21/ops/tke-docker/init/tke-秘钥/ali/_ack-self-build.pem}"
NODES="${NODES:-8.217.82.91 8.217.222.92 8.217.206.77}"
TAG="${TAG:-latest}"
OUT="$ROOT/.build"

mkdir -p "$OUT"
cd "$ROOT"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 "$GO" build -trimpath -ldflags="-s -w" -o "$OUT/backend" ./cmd/backend
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 "$GO" build -trimpath -ldflags="-s -w" -o "$OUT/client" ./cmd/client
python3 "$ROOT/oci_pack.py" "$OUT/backend" "probe.local/backend:$TAG" "$OUT/backend.tar" "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
python3 "$ROOT/oci_pack.py" "$OUT/client" "probe.local/client:$TAG" "$OUT/client.tar" "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

ssh_opts=(-i "$KEY" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 -o BatchMode=yes)
for host in $NODES; do
  printf '==> loading images on %s\n' "$host"
  scp -i "$KEY" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    "$OUT/backend.tar" "root@$host:/tmp/probe-backend.tar" >/dev/null
  scp -i "$KEY" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    "$OUT/client.tar" "root@$host:/tmp/probe-client.tar" >/dev/null
  ssh "${ssh_opts[@]}" "root@$host" '
    ctr -n k8s.io images rm -f probe.local/backend:'"$TAG"' probe.local/client:'"$TAG"' >/dev/null 2>&1 || true
    ctr -n k8s.io images import /tmp/probe-backend.tar >/dev/null
    ctr -n k8s.io images import /tmp/probe-client.tar >/dev/null
    rm -f /tmp/probe-backend.tar /tmp/probe-client.tar
    ctr -n k8s.io images ls -q | grep -E "probe.local/(backend|client):" | sort -u
  '
done
echo "IMAGES_READY tag=$TAG"
