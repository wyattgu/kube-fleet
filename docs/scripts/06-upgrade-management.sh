#!/usr/bin/env bash
# 在 Mac 执行。保留节点状态和集群，仅更新管理程序。
set -euo pipefail
cd /Users/gus/git/21/atlas/kube-fleet
KEY='/Users/gus/git/21/ops/tke-docker/init/tke-秘钥/ali/_ack-self-build.pem'
SSH=(-i "$KEY" -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=accept-new)
IPS=(8.217.82.91 8.217.222.92 8.217.206.77)
GO="$(command -v go || true)"
if [ -z "$GO" ]; then GO=/usr/local/go/bin/go; fi
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
STATUS="$(ssh "${SSH[@]}" root@8.217.82.91 '/usr/local/bin/controller status -f /etc/kube-fleet/cluster.yaml')"
# 仅允许已安装成功，或停在失败预检且尚未派发 reset 的队列。
printf '%s' "$STATUS" | python3 -c '
import json, sys
rows = json.load(sys.stdin)
checks = [r for r in rows if r["task"] == "uninstall-check"]
failed_precheck = any(r["status"] == "failed" for r in checks)
for r in rows:
    task, status = r["task"], r["status"]
    if status == "succeeded":
        if task.startswith("uninstall-") and task != "uninstall-check":
            sys.exit("卸载已开始，停止升级")
        continue
    if failed_precheck and task.startswith("uninstall-") and status == "pending":
        continue
    if failed_precheck and task == "uninstall-check" and status == "failed":
        continue
    sys.exit("存在运行中或不可替换的任务，停止升级")
if not rows:
    sys.exit("没有任务记录")
'

CGO_ENABLED=0 GOOS=linux GOARCH=amd64 "$GO" build -o "$TMP/agent" ./cmd/agent
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 "$GO" build -o "$TMP/controller" ./cmd/controller
for ip in "${IPS[@]}"; do
  ssh "${SSH[@]}" "root@$ip" 'install -d -m 0700 /root/kube-fleet-upgrade'
  scp "${SSH[@]}" "$TMP/agent" "root@$ip:/root/kube-fleet-upgrade/agent"
  ssh "${SSH[@]}" "root@$ip" 'set -e; install -m 0755 /root/kube-fleet-upgrade/agent /usr/local/bin/agent.new; mv -f /usr/local/bin/agent.new /usr/local/bin/agent; systemctl restart kube-fleet-agent; systemctl is-active --quiet kube-fleet-agent'
done
scp "${SSH[@]}" "$TMP/controller" root@8.217.82.91:/root/kube-fleet-upgrade/controller
ssh "${SSH[@]}" root@8.217.82.91 'set -e; install -m 0755 /root/kube-fleet-upgrade/controller /usr/local/bin/controller.new; mv -f /usr/local/bin/controller.new /usr/local/bin/controller; systemctl restart kube-fleet-controller; systemctl is-active --quiet kube-fleet-controller'
echo '管理程序已更新。已有节点没有安装前快照，只能选择 legacy-cluster 清理。'
