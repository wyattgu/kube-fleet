#!/usr/bin/env bash
# ==============================================================================
# 三节点安装 · 主安装脚本（提取自 docs/三节点安装.md 第 2 节）
# 执行位置：Mac 本地终端（需 Go 1.23+、SSH、root 密钥登录）
# 作用：安装系统软件、下发二进制、启动 Controller/Agent、提交集群安装
#
# 阶段总览：
#   阶段 0  本地环境与参数
#   阶段 1  前置检查：三台节点是否为全新 amd64 机器
#   阶段 2  本地交叉编译 Linux/amd64 的 agent 与 controller
#   阶段 3  分发并安装 Agent 到三台节点（此时不启动）
#   阶段 4  在 master1 安装 Controller + Helm + Calico 离线包并启动 Controller
#   阶段 5  三台节点分别注册 Agent（拉取 ca.crt / token，enroll 并启动）
#   阶段 6  提交安装计划（controller apply）
#
# 注意：仅用于全新节点；遇错即停，先查报错，不要重复执行整段。
# ==============================================================================
set -euo pipefail

# ------------------------------------------------------------------------------
# 阶段 0：本地环境与参数
# ------------------------------------------------------------------------------
cd /Users/gus/git/21/atlas/kube-fleet

KEY='/Users/gus/git/21/ops/tke-docker/init/tke-秘钥/ali/_ack-self-build.pem'
test -r "$KEY"

GO="$(command -v go || true)"
if [ -z "$GO" ]; then
  GO=/usr/local/go/bin/go
fi
test -x "$GO"

# SSH 公共选项：指定密钥、非交互、超时 15s、首次连接自动接受主机密钥
SSH=(-i "$KEY" -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=accept-new)

IPS=(8.217.82.91 8.217.222.92 8.217.206.77)
NAMES=(master1 master2 master3)
M="${IPS[0]}"                     # master1：Controller 所在节点，也是安装入口

# 本机临时目录：存放二进制与临时令牌，退出时清理
TMP="$(mktemp -d)"
chmod 700 "$TMP"
trap 'rm -rf "$TMP"' EXIT

# ------------------------------------------------------------------------------
# 阶段 1：前置检查（三台节点均须为 x86_64、无已有集群/状态、私网地址可见）
# ------------------------------------------------------------------------------
for ip in "${IPS[@]}"; do
  echo '==> 阶段 1/6 前置检查：'"$ip"
  ssh "${SSH[@]}" "root@$ip" 'test "$(uname -m)" = x86_64 && test ! -e /etc/kubernetes/admin.conf && test ! -e /etc/kube-fleet/controller/state.json && test ! -e /etc/kube-fleet/agent/client.key && ip -4 addr show'
done

# ------------------------------------------------------------------------------
# 阶段 2：本地交叉编译（静态二进制，供 Linux amd64 节点运行）
# ------------------------------------------------------------------------------
echo '==> 阶段 2/6 编译 Linux amd64 二进制'
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 "$GO" build -o "$TMP/agent" ./cmd/agent
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 "$GO" build -o "$TMP/controller" ./cmd/controller

# ------------------------------------------------------------------------------
# 阶段 3：分发 Agent 到三台节点并安装 systemd unit（先不启动，等注册）
# ------------------------------------------------------------------------------
for ip in "${IPS[@]}"; do
  echo '==> 阶段 3/6 安装 Agent 到 '"$ip"
  ssh "${SSH[@]}" "root@$ip" 'set -e; install -d -m 0700 /root/kube-fleet-upload /etc/kube-fleet /opt/kube-fleet; install -d -m 0755 /etc/apt/keyrings'
  scp "${SSH[@]}" "$TMP/agent" deploy/agent.service "root@$ip:/root/kube-fleet-upload/"
  ssh "${SSH[@]}" "root@$ip" 'install -m 0755 /root/kube-fleet-upload/agent /usr/local/bin/agent && install -m 0644 /root/kube-fleet-upload/agent.service /etc/systemd/system/kube-fleet-agent.service && systemctl daemon-reload'
done

# ------------------------------------------------------------------------------
# 阶段 4：配置 master1 并启动 Controller（远程执行，以下 heredoc 在 master1 上运行）
#   4.1 上传 controller 二进制、service、集群配置与 Calico values
#   4.2 安装系统依赖与 Helm（校验 sha256sum）
#   4.3 拉取 Calico tigera-operator chart 与原生 CRD 离线包
#   4.4 启动 kube-fleet-controller，等待 admin.sock 与 master3 令牌就绪（最多 120s）
# ------------------------------------------------------------------------------
echo '==> 阶段 4/6 配置并启动 master1 上的 Controller'
scp "${SSH[@]}" "$TMP/controller" deploy/controller.service examples/cluster.yaml examples/calico-lab-values.yaml "root@$M:/root/kube-fleet-upload/"

ssh "${SSH[@]}" "root@$M" bash -s <<'REMOTE'
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

# 4.1 安装 Controller 二进制、systemd unit 与配置文件
echo '==> [master1] 4.1 安装 Controller 与配置文件'
apt-get update
apt-get install -y ca-certificates curl tar
install -m 0755 /root/kube-fleet-upload/controller /usr/local/bin/controller
install -m 0644 /root/kube-fleet-upload/controller.service /etc/systemd/system/kube-fleet-controller.service
install -m 0600 /root/kube-fleet-upload/cluster.yaml /etc/kube-fleet/cluster.yaml
install -m 0644 /root/kube-fleet-upload/calico-lab-values.yaml /opt/kube-fleet/calico-values.yaml

# 4.2 下载并校验 Helm v3.18.6，临时目录用完即删
echo '==> [master1] 4.2 安装 Helm'
cd "$(mktemp -d)"
D="$PWD"
curl -fL --retry 3 -O https://get.helm.sh/helm-v3.18.6-linux-amd64.tar.gz
curl -fL --retry 3 -O https://get.helm.sh/helm-v3.18.6-linux-amd64.tar.gz.sha256sum
sha256sum -c helm-v3.18.6-linux-amd64.tar.gz.sha256sum
tar -xzf helm-v3.18.6-linux-amd64.tar.gz
install -m 0755 linux-amd64/helm /usr/local/bin/helm
cd /
rm -rf "$D"

# 4.3 预拉取 Calico v3.33.1 的 tigera-operator chart 与 CRD 离线包
echo '==> [master1] 4.3 拉取 Calico charts 与 CRD'
D="$(mktemp -d)"
cd "$D"
helm pull oci://quay.io/calico/charts/tigera-operator --version v3.33.1
install -m 0644 ./*.tgz /opt/kube-fleet/tigera.tgz
rm -f ./*.tgz
helm repo add projectcalico https://docs.tigera.io/calico/charts
helm repo update projectcalico
helm pull projectcalico/crd.projectcalico.org.v1 --version v3.33.1
install -m 0644 ./*.tgz /opt/kube-fleet/native-crds.tgz
cd /
rm -rf "$D"

# 4.4 启动 Controller 并等待 admin.sock 与全部节点注册令牌生成
echo '==> [master1] 4.4 启动 Controller 并等待就绪'
systemctl daemon-reload
systemctl enable --now kube-fleet-controller
for i in $(seq 1 60); do
  if test -S /etc/kube-fleet/controller/admin.sock && test -f /etc/kube-fleet/controller/enrollment/master3.token; then
    exit 0
  fi
  sleep 2
done
journalctl -u kube-fleet-controller -n 80 --no-pager
exit 1
REMOTE

# ------------------------------------------------------------------------------
# 阶段 5：三节点 Agent 注册（从 master1 取 CA 与各自 token，enroll 后启动 Agent）
# ------------------------------------------------------------------------------
for i in 0 1 2; do
  ip="${IPS[$i]}"
  name="${NAMES[$i]}"
  echo '==> 阶段 5/6 注册 '"$name" "($ip)"
  ssh "${SSH[@]}" "root@$M" 'cat /etc/kube-fleet/controller/ca.crt' > "$TMP/ca.crt"
  ssh "${SSH[@]}" "root@$M" "cat /etc/kube-fleet/controller/enrollment/$name.token" > "$TMP/$name.token"
  chmod 600 "$TMP/ca.crt" "$TMP/$name.token"
  scp "${SSH[@]}" "$TMP/ca.crt" "$TMP/$name.token" "root@$ip:/root/kube-fleet-upload/"
  ssh "${SSH[@]}" "root@$ip" "set -e; /usr/local/bin/agent enroll --server https://10.100.5.109:8443 --ca /root/kube-fleet-upload/ca.crt --token-file /root/kube-fleet-upload/$name.token; rm -f /root/kube-fleet-upload/$name.token; systemctl enable --now kube-fleet-agent"
done

# ------------------------------------------------------------------------------
# 阶段 6：提交安装计划，由 Controller 下发任务到各节点 Agent
# ------------------------------------------------------------------------------
echo '==> 阶段 6/6 提交安装'
ssh "${SSH[@]}" "root@$M" '/usr/local/bin/controller apply -f /etc/kube-fleet/cluster.yaml'
echo '已提交。请执行 02-watch-status.sh 查看进度（可另开终端执行 03-watch-agent-logs.sh）。'
