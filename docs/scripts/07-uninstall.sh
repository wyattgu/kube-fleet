#!/usr/bin/env bash
# 在 Mac 执行。默认只显示计划，--execute 才会请求确认并提交。
set -euo pipefail
KEY='/Users/gus/git/21/ops/tke-docker/init/tke-秘钥/ali/_ack-self-build.pem'
SSH=(-i "$KEY" -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=accept-new)
MODE="${1:-full}"
ACTION="${2:-}"
case "$MODE" in full|cluster|legacy-cluster) ;; *) echo '模式应为 full、cluster 或 legacy-cluster' >&2; exit 2 ;; esac
if [ -n "$ACTION" ] && [ "$ACTION" != "--execute" ]; then echo '第二参数应为 --execute' >&2; exit 2; fi
if [ "$#" -gt 2 ]; then exit 2; fi
ssh "${SSH[@]}" root@8.217.82.91 "/usr/local/bin/controller uninstall -f /etc/kube-fleet/cluster.yaml --mode $MODE"
if [ "$ACTION" != "--execute" ]; then exit 0; fi
CONFIRM="DELETE:10.100.5.109:6443:$MODE"
printf '永久删除集群数据。请完整输入 %s 确认：' "$CONFIRM"
IFS= read -r INPUT </dev/tty
if [ "$INPUT" != "$CONFIRM" ]; then echo '已取消。'; exit 1; fi
ssh "${SSH[@]}" root@8.217.82.91 "/usr/local/bin/controller uninstall -f /etc/kube-fleet/cluster.yaml --mode $MODE --confirm '$CONFIRM'"
echo '已提交。使用 02-watch-status.sh 查看进度。'
