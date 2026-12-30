#!/usr/bin/env bash
# ==============================================================================
# 三节点安装 · 查看安装进度（提取自 docs/三节点安装.md 第 3 节）
# 执行位置：Mac 本地终端，在 01-install-three-nodes.sh 完成后执行
# 作用：实时跟踪 Controller 的任务队列，安装通常需数分钟到数十分钟
# 退出：按 Ctrl+C 仅退出观察，不影响远端安装（失败后队列会暂停，不会自动重试）
# ==============================================================================
set -euo pipefail

KEY='/Users/gus/git/21/ops/tke-docker/init/tke-秘钥/ali/_ack-self-build.pem'

ssh -i "$KEY" \
  root@8.217.82.91 \
  '/usr/local/bin/controller status -f /etc/kube-fleet/cluster.yaml --watch'
