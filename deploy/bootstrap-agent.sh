#!/usr/bin/env bash
set -euo pipefail
umask 077
DIR=/etc/kube-fleet/bootstrap
STATE=/etc/kube-fleet/agent
if [ -s "$STATE/client.crt" ]; then
  systemctl enable --now kube-fleet-agent.service
  exit 0
fi
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y ca-certificates curl
SERVER="$(cat "$DIR/server")"
ARCH="$(cat "$DIR/arch")"
HASH="$(cat "$DIR/sha256")"
NAME="$(cat "$DIR/name")"
IP="$(cat "$DIR/ip")"
case "$SERVER" in https://*) ;; *) echo 'HTTPS required' >&2; exit 1 ;; esac
case "$ARCH" in amd64|arm64) ;; *) exit 1 ;; esac
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
printf 'Authorization: Bearer %s\n' "$(cat "$DIR/token")" > "$TMP/header"
curl --fail --silent --show-error --retry 3 --cacert "$DIR/ca.crt" --header @"$TMP/header" "$SERVER/bootstrap/agent?arch=$ARCH" -o "$TMP/agent"
printf '%s  %s\n' "$HASH" "$TMP/agent" | sha256sum --check -
install -m 0755 "$TMP/agent" /usr/local/bin/agent
/usr/local/bin/agent register --server "$SERVER" --ca "$DIR/ca.crt" --token-file "$DIR/token" --name "$NAME" --ip "$IP"
rm -f "$DIR/token"
systemctl enable --now kube-fleet-agent.service
