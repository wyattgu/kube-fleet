# 部署

## 环境要求

| 项 | 要求 |
| --- | --- |
| 操作系统 | Debian（`/etc/os-release` 含 `ID=debian`），Linux amd64 或 arm64 |
| 权限 | root（`flight`、`generate`、`init`、`node` 均要求 root） |
| 工具链 | 仅 master1 构建需要 Go 1.23+；其他节点由引导脚本下载二进制，无需 Go |
| 网络 | 三节点私网互通；放行 TCP 8443、6443、2379/2380、10250 及 UDP 4789；可访问 `pkgs.k8s.io`、`quay.io`、`get.helm.sh` |
| 主机 | 关闭 Swap、根分区至少 4 GiB 可用、宿主机/Pod/Service 网段不重叠 |

## 构建与安装

在 master1 的工程根目录构建统一入口：

```bash
go build -o /usr/local/bin/controller ./cmd/controller
controller --help
```

交叉编译供同架构节点使用（所有节点须与 master1 保持相同 CPU 架构）：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /tmp/controller-linux-amd64 ./cmd/controller
```

`init` 会把当前运行的同一二进制通过 `/publish-fleet` 发给其他节点，引导脚本校验 SHA256 后安装到 `/usr/local/bin/controller`。

## 配置参考

`controller generate --network calico|cilium`（默认 `calico`）生成以下文件（不覆盖已有文件）：

| 文件 | 用途 |
| --- | --- |
| `/etc/kube-fleet/cluster.yaml` | 集群拓扑、版本、系统包与网络配置 |
| `/etc/kube-fleet/calico-values.yaml` 或 `/etc/kube-fleet/cilium-values.yaml` | 选定 CNI 的 Helm values 模板 |
| `/etc/kube-fleet/generated/kube-fleet-controller.service` | Controller 服务单元模板 |
| `/etc/kube-fleet/generated/kube-fleet-node.service` | 节点服务单元模板 |

`cluster.yaml` 字段说明（默认值以 `generate` 输出为准）：

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `stateDir` | `/etc/kube-fleet/controller` | Controller CA、证书、状态与分发产物目录 |
| `listen` | `<本机私网IP>:8443` | Controller HTTPS 监听地址 |
| `tlsHost` | `<本机私网IP>` | 服务端证书 CN/SAN，节点必须可访问 |
| `system.packages` | `golang-go`, `git`, `curl` | 节点系统安装阶段 APT 包 |
| `system.runtime` | `containerd` | 唯一支持的容器运行时 |
| `system.kubernetesPackages` | `true` | 从 `pkgs.k8s.io` 安装并 hold kubelet/kubeadm/kubectl |
| `cluster.version` | `v1.37.4` | Kubernetes 版本（`v1.<minor>.<patch>`），决定 APT 仓库 minor |
| `cluster.aptVersion` | `1.37.4-1.1` | APT 精确包版本（`kubelet=/kubeadm=/kubectl=`） |
| `cluster.endpoint` | `<本机私网IP>:6443` | kubeadm join 与 kubectl 使用的 API 入口 |
| `cluster.network` | `calico` | `generate` 支持 `calico`、`cilium`；`flannel` 需自带本地 Chart |
| `cluster.podCIDR` | `10.244.0.0/16` | Pod 网段唯一权威来源；`init` 会按此值渲染 CNI values（Calico `installation.calicoNetwork.ipPools[0].cidr`、Cilium `ipam.operator.clusterPoolIPv4PodCIDRList[0]`） |
| `cluster.serviceCIDR` | `10.96.0.0/12` | Service 网段（由 kubeadm 使用） |
| `cluster.chart` | Calico `/opt/kube-fleet/tigera.tgz`；Cilium `/opt/kube-fleet/cilium.tgz` | 本地 Helm Chart（缺失时自动拉取） |
| `cluster.crdChart` | Calico `/opt/kube-fleet/native-crds.tgz`；Cilium 留空 | Calico CRD Chart（缺失时自动下载）；Cilium 无需 |
| `cluster.values` | Calico `/etc/kube-fleet/calico-values.yaml`；Cilium `/etc/kube-fleet/cilium-values.yaml` | Helm values 文件，除受管字段外可自定义 |
| `cluster.replaceProxy` | `false` | 仅 Cilium 有效；为 `true` 时 `kubeadm init` 跳过 kube-proxy，values 渲染 `kubeProxyReplacement: "true"` |
| `nodes[]` | 首节点为本机 | `name`、`ip`、`role`（`control-plane` 或 `worker`）；首节点必须是本地控制平面，控制平面数量须为正奇数 |

### CNI values 与 `cluster.yaml` 的关系

`calico-values.yaml` / `cilium-values.yaml` 中的 `cidr` 模板默认值仅用于初次生成。`controller init` 每次运行都会按当前 `cluster.yaml` 重新渲染受管字段（PodCIDR，以及 Cilium 的 `kubeProxyReplacement`），其余自定义项保持不变。若修改 `cluster.yaml` 后尚未执行 `init`，`controller flight` 会给出 `Values sync` WARN 提示；`init` 后即一致。

## 资产准备

`controller init` 会自动准备 Helm `v3.18.6`（校验 SHA256）与所选 CNI 的 Chart：

| CNI | Chart 来源 | 默认版本 |
| --- | --- | --- |
| Calico | `oci://quay.io/calico/charts/tigera-operator` + Calico CRD release URL | `v3.33.1` |
| Cilium | `oci://quay.io/cilium/charts/cilium` | `1.20.0` |

离线环境可预先把 Chart 放到 `cluster.chart` / `cluster.crdChart` 指向的绝对路径；`flannel` 等其他 CNI 必须自带本地 Chart 与 values。`flight` 会检查这些资产是否存在。

## 安装与验收

标准流程按 [三节点安装](三节点安装.md) 执行：

```bash
controller flight
controller generate --network calico   # 或 --network cilium
# 编辑 cluster.yaml（含 podCIDR、节点、可选 replaceProxy）与 CNI values 其他自定义项
controller flight
controller init                        # 按 cluster.yaml 渲染 CNI values 并提交安装任务
# 通过云平台可信渠道分发 bundles/<name>/cloud-init.yaml 或 bootstrap.sh
controller watch
controller status
```

`controller status` 对编排状态、API Server、节点 Ready、控制面静态 Pod、系统 Pod/Deployment、CoreDNS、Calico、etcd 与证书做分级验收；`--json` 输出结构化报告，存在 FAIL 时返回非零退出码。

## 重建与旧状态

- `generate` 不覆盖已有配置；`init` 不覆盖旧的 Controller 状态与 `state.json`。
- 若节点残留旧 Controller CA 的 `/etc/kube-fleet/agent/` 凭据，重建集群时不会自动覆盖，需核对后清理该目录再重新引导。
- 已有旧版集群状态不能直接套用本流程初始化，须先核查与备份，按 [卸载与还原](uninstall.md) 处理。

日常运维见 [日常运维](operations.md)，组件通信见 [架构](architecture.md)。
