#!/usr/bin/env bash
# ==============================================================================
# 三节点安装 · 基础组件与版本巡检（节点本机执行，无需 SSH / 密钥）
# 执行位置：任意节点服务器上，直接 bash 05-check-components.sh
# 用途：查看系统、容器运行时、Kubernetes、Helm/Calico、kube-fleet 的安装情况与版本
# 特点：组件缺失不会中断，逐项显示「未安装 / 未就绪」，便于判断安装进度
#
# 期望版本（来自 examples/cluster.yaml 与安装文档）：
#   Kubernetes v1.37.4 (apt 1.37.4-1.1) · Calico v3.33.1 · Helm v3.18.6 · containerd
#
# 提示：
#   - ctr image ls 默认看 default 命名空间；K8s 镜像在 k8s.io 命名空间：ctr -n k8s.io images ls
#   - helm list 默认看 default 命名空间；Calico 在 tigera-operator 命名空间：helm list -A
# ==============================================================================
# 故意不用 set -e：未安装组件不应让巡检中断
set -uo pipefail

section() {
  printf '\n========== %s ==========\n' "$1"
}

check_cmd() {
  local label="$1" cmd="$2"
  shift 2
  if command -v "$cmd" >/dev/null 2>&1; then
    printf '%-26s: %s\n' "$label" "$("$cmd" "$@" 2>&1 | head -n 1)"
  else
    printf '%-26s: 未安装\n' "$label"
  fi
}

check_unit() {
  local unit="$1"
  if command -v systemctl >/dev/null 2>&1; then
    printf '%-26s: active=%s  enabled=%s\n' \
      "$unit" \
      "$(systemctl is-active "$unit" 2>/dev/null || echo inactive)" \
      "$(systemctl is-enabled "$unit" 2>/dev/null || echo disabled)"
  else
    printf '%-26s: 无 systemd\n' "$unit"
  fi
}

check_file() {
  local label="$1" path="$2"
  if [ -e "$path" ]; then
    printf '%-26s: 存在  %s\n' "$label" "$path"
  else
    printf '%-26s: 不存在  %s\n' "$label" "$path"
  fi
}

printf '基础组件与版本巡检 @ %s\n' "$(date '+%F %T')"

# ------------------------------------------------------------------------------
# 阶段 1：系统与内核
# ------------------------------------------------------------------------------
section '1. 系统与内核'
printf '%-26s: %s\n' 'hostname' "$(hostname)"
printf '%-26s: %s\n' 'OS' "$(. /etc/os-release 2>/dev/null && echo "${PRETTY_NAME:-未知}")"
printf '%-26s: %s\n' 'kernel / arch' "$(uname -srm)"
printf '%-26s: %s\n' 'uptime' "$(uptime -p 2>/dev/null || uptime)"
ip -4 -br addr show 2>/dev/null | sed 's/^/私网地址                  : /'

# ------------------------------------------------------------------------------
# 阶段 2：容器运行时（containerd / ctr / runc / CNI / 镜像）
# ------------------------------------------------------------------------------
section '2. 容器运行时'
check_cmd 'containerd' containerd --version
check_cmd 'ctr' ctr --version
check_cmd 'runc' runc --version
check_cmd 'crictl' crictl version
check_unit 'containerd.service'
printf '%-26s: default=%s  k8s.io=%s\n' 'ctr image 数量' \
  "$(ctr images ls 2>/dev/null | tail -n +2 | wc -l | tr -d ' ')" \
  "$(ctr -n k8s.io images ls 2>/dev/null | tail -n +2 | wc -l | tr -d ' ')"
if command -v ctr >/dev/null 2>&1; then
  printf '%s\n' '--- ctr -n k8s.io images ls（前 15 条）---'
  ctr -n k8s.io images ls 2>/dev/null | head -n 16
fi
if [ -d /opt/cni/bin ]; then
  printf '%-26s: %s\n' 'CNI 插件' "$(ls /opt/cni/bin 2>/dev/null | tr '\n' ' ')"
else
  printf '%-26s: 未安装\n' 'CNI 插件'
fi

# ------------------------------------------------------------------------------
# 阶段 3：Kubernetes 组件（kubeadm / kubelet / kubectl、apt 版本、kubeconfig）
# ------------------------------------------------------------------------------
section '3. Kubernetes 组件（期望 v1.37.4 / apt 1.37.4-1.1）'
check_cmd 'kubeadm' kubeadm version -o short
check_cmd 'kubelet' kubelet --version
check_cmd 'kubectl' kubectl version --client
check_unit 'kubelet.service'
printf '%s\n' '--- dpkg 已安装版本 ---'
dpkg-query -W -f='${binary:Package} ${Version}\n' kubelet kubeadm kubectl containerd 2>/dev/null \
  || printf '（无 apt 安装的 K8s / containerd 包）\n'
check_file 'admin.conf' /etc/kubernetes/admin.conf
check_file '~/.kube/config' /root/.kube/config

# ------------------------------------------------------------------------------
# 阶段 4：Helm 与 Calico（chart 离线包及发布状态）
# ------------------------------------------------------------------------------
section '4. Helm 与 Calico（期望 Helm v3.18.6 / Calico v3.33.1）'
check_cmd 'helm' helm version --short
printf '%s\n' '--- helm list -A（全命名空间）---'
if command -v helm >/dev/null 2>&1; then
  helm list -A 2>/dev/null || printf '（集群不可达或 helm 未初始化）\n'
else
  printf '（helm 未安装）\n'
fi
for chart in /opt/kube-fleet/tigera.tgz /opt/kube-fleet/native-crds.tgz; do
  if [ -f "$chart" ]; then
    ver="$(tar -xzOf "$chart" '*/Chart.yaml' 2>/dev/null | grep -m1 '^version:' | awk '{print $2}')"
    printf '%-26s: %s (version=%s)\n' "$(basename "$chart")" '已就绪' "${ver:-未知}"
  else
    printf '%-26s: 不存在\n' "$(basename "$chart")"
  fi
done
check_file 'calico-values.yaml' /opt/kube-fleet/calico-values.yaml

# ------------------------------------------------------------------------------
# 阶段 5：kube-fleet Agent / Controller 与集群配置状态
# ------------------------------------------------------------------------------
section '5. kube-fleet Agent / Controller'
printf '%-26s: %s\n' 'agent 二进制' "$(test -x /usr/local/bin/agent && ls -l /usr/local/bin/agent || echo 未安装)"
printf '%-26s: %s\n' 'controller 二进制' "$(test -x /usr/local/bin/controller && ls -l /usr/local/bin/controller || echo 未安装)"
check_unit 'kube-fleet-agent.service'
check_unit 'kube-fleet-controller.service'
check_file 'cluster.yaml' /etc/kube-fleet/cluster.yaml
check_file 'controller state.json' /etc/kube-fleet/controller/state.json
check_file 'controller admin.sock' /etc/kube-fleet/controller/admin.sock
if [ -d /etc/kube-fleet/controller/enrollment ]; then
  printf '%-26s: %s\n' 'enrollment 令牌' "$(ls /etc/kube-fleet/controller/enrollment/*.token 2>/dev/null | wc -l | tr -d ' ') 个"
else
  printf '%-26s: 未生成\n' 'enrollment 令牌'
fi

# ------------------------------------------------------------------------------
# 阶段 6：集群视图（仅当 kubeconfig 存在时）
# ------------------------------------------------------------------------------
section '6. 集群视图'
KUBECONFIG_FILE=''
for f in /root/.kube/config /etc/kubernetes/admin.conf; do
  if [ -r "$f" ]; then
    KUBECONFIG_FILE="$f"
    break
  fi
done
if [ -n "$KUBECONFIG_FILE" ]; then
  printf '%s\n' "--- 使用 KUBECONFIG=$KUBECONFIG_FILE ---"
  kubectl --kubeconfig "$KUBECONFIG_FILE" version 2>/dev/null | head -n 6
  kubectl --kubeconfig "$KUBECONFIG_FILE" get nodes -o wide 2>/dev/null || printf '（API 尚不可用）\n'
else
  printf '（尚无 kubeconfig，集群可能尚未初始化）\n'
fi

printf '\n巡检结束。\n'
