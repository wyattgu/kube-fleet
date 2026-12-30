#!/usr/bin/env bash
# ==============================================================================
# 三节点安装 · 集群验证（提取自 docs/三节点安装.md 第 4 节）
# 执行位置：Mac 本地终端，在 02-watch-status.sh 显示安装完成后执行
# 作用：检查三台节点均为 Ready，并列出所有 Pod 与 kube-system Pod
# 后续：三控制平面就绪后，生产环境仍需配置独立的高可用 API 入口
#       （当前 API 指向 master1 私网地址，master1 失联会影响入口）
# ==============================================================================
set -euo pipefail

KEY='/Users/gus/git/21/ops/tke-docker/init/tke-秘钥/ali/_ack-self-build.pem'

ssh -i "$KEY" \
  root@8.217.82.91 \
  'set -e; export KUBECONFIG=/root/.kube/config; kubectl get nodes -o wide; kubectl get pods -A -o wide; kubectl -n kube-system get pods'
