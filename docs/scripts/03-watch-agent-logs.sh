#!/usr/bin/env bash
# ==============================================================================
# 三节点安装 · 查看实时 Agent 日志（提取自 docs/三节点安装.md 第 3 节）
# 执行位置：Mac 本地终端，另开一个终端与 02-watch-status.sh 并行执行
# 作用：实时查看 master1 的 kube-fleet-agent 执行日志
# 说明：查看 master2 / master3 时，把 IP 换成 8.217.222.92 / 8.217.206.77
#       查看 Controller 日志：journalctl -u kube-fleet-controller -n 100 --no-pager
# 退出：按 Ctrl+C 只退出日志查看，不影响远端安装
# ==============================================================================
set -euo pipefail

KEY='/Users/gus/git/21/ops/tke-docker/init/tke-秘钥/ali/_ack-self-build.pem'
HOST='8.217.82.91'          # master1；master2=8.217.222.92，master3=8.217.206.77

ssh -i "$KEY" \
  "root@$HOST" \
  'journalctl -u kube-fleet-agent -f'
