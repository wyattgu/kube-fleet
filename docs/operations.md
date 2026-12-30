# 日常运维

## 安装后验收：`controller status`

在 master1 执行 `controller status` 一次性完成安装后检测，输出分级检查项与状态数据：

| 层级 | 检查项 |
| --- | --- |
| 编排 | 配置加载、`kube-fleet-controller.service` / `kube-fleet-node.service`、Controller 8443 端口、任务队列成功/失败数、卸载状态 |
| 控制面 | API Server `/readyz`、节点数量与 Ready（对照 `cluster.yaml` 期望）、etcd/apiserver/controller-manager/scheduler 静态 Pod 副本数、ComponentStatus、证书最短剩余有效期 |
| 数据与网络 | etcd 各控制平面 2379 `/health` 与成员数、CoreDNS、CNI 检查、系统命名空间 Deployment 与异常 Pod |

CNI 检查按 `cluster.yaml` 的 `network` 分支执行：

- `calico`：`calico-system/calico-node` DaemonSet 就绪副本数与 `ippools.crd.projectcalico.org` 网段（对照 `podCIDR`）。
- `cilium`：`kube-system/cilium` DaemonSet 就绪副本数、`ciliumnodes.cilium.io` 数量（对照节点数）与每个 CiliumNode 的 IPAM `podCIDRs`（对照 `podCIDR`，不一致时 WARN）；`replaceProxy=true` 时校验 `kube-proxy` DaemonSet 已不存在。

- 支持 `--config`、`--kubeconfig`、`--state-dir` 覆盖默认路径；`--json` 输出结构化报告。
- 任何 `FAIL` 返回非零退出码，`WARN` 仅提示不阻断；`INFO` 表示当前版本或环境不支持该项检测（如 Kubernetes 1.37 已移除 `ComponentStatus` 端点）。
- JSON 报告字段：`generatedAt`、`cluster`（版本、endpoint、网络、CIDR、期望节点/控制平面数）、`summary`（ok/warn/fail/healthy）、`checks`、`nodes`、`jobs`、`pods`、`etcd`。

## 状态与日志

```bash
controller watch
kubectl --kubeconfig /etc/kubernetes/admin.conf get nodes -o wide
kubectl --kubeconfig /etc/kubernetes/admin.conf get pods -A
```

按角色查看服务日志：

```bash
journalctl -u kube-fleet-controller -n 100 --no-pager
journalctl -u kube-fleet-node -n 100 --no-pager
journalctl -u kubelet -n 100 --no-pager
```

### 关键文件与目录

| 路径 | 用途 |
| --- | --- |
| `/usr/local/bin/controller` | 统一二进制（Controller 与 Agent 共用） |
| `/etc/kube-fleet/cluster.yaml` | 集群拓扑、版本、系统包与网络配置 |
| `/etc/kube-fleet/calico-values.yaml` 或 `/etc/kube-fleet/cilium-values.yaml` | CNI Helm values（`init` 按 `cluster.yaml` 渲染受管字段） |
| `/etc/kube-fleet/generated/` | `generate` 生成的 systemd 单元模板 |
| `/etc/kube-fleet/fleet-managed` | 本流程管理标记，防止误覆盖旧状态 |
| `/etc/kube-fleet/node.yaml` | 节点侧 Controller 地址、CA 与注册令牌引用 |
| `/etc/kube-fleet/bootstrap/` | 节点引导令牌、CA、二进制校验和与下载脚本 |
| `/etc/kube-fleet/agent/` | 节点 mTLS 客户端证书、私钥与 Controller 地址 |
| `/etc/kube-fleet/controller/` | Controller CA、服务端证书、任务状态 `state.json`、`admin.sock` 与分发产物 |
| `/etc/kube-fleet/bundles/<name>/` | 节点专属引导文件（含短期令牌，root 专用） |
| `/var/lib/kube-fleet/install-state.json` | 安装前系统快照，供 `full`/`cluster` 模式还原 |
| `/etc/containerd/config.toml`、`/etc/sysctl.d/90-kube-fleet.conf`、`/etc/modules-load.d/kube-fleet.conf` | 受管 containerd 与内核参数 |
| `/etc/apt/keyrings/kube-fleet.gpg`、`/etc/apt/sources.list.d/kube-fleet.list` | 受管 Kubernetes APT 源 |

## 证书与令牌

- 节点客户端证书有效期 1 年，Agent 在到期前 48 小时自动通过 `/renew` 续期；证书签发与节点身份由 Controller CA 绑定，令牌不撤销已签发证书。
- Kubernetes 组件证书使用 `kubeadm certs check-expiration` 检查；`controller status` 会报告最短剩余有效期（低于 30 天为 WARN）。Controller 服务端证书位于 `/etc/kube-fleet/controller/server.crt`，轮换时须由同一 Controller CA 签发，更换 CA 时才需同步更新节点侧 `ca.crt` 与 `node.yaml` 引用。
- 引导下载令牌有效期 24 小时，节点注册令牌一次性。令牌过期且节点尚未注册时，可在 master1 重新运行 `controller init` 生成未注册节点的引导文件并安全分发；已注册节点无需处理。

## 常见故障

| 现象 | 排查顺序 |
| --- | --- |
| `flight` 出现 FAIL | 先按提示处理系统、Swap、磁盘或网络问题，再重新执行 `flight` |
| `flight` 出现 `Values sync` WARN | CNI values 与 `cluster.yaml` 的 `podCIDR` / `replaceProxy` 不一致，执行 `controller init` 重新渲染或手动对齐 |
| 节点未上线 | 核对节点专属 `bootstrap.sh`/`cloud-init.yaml` 与 IP，检查私网路由、8443 连通性、CA 与 `kube-fleet-node` 日志 |
| Controller 日志反复出现 `tls: bad certificate` | 节点残留旧 Controller CA 的 `/etc/kube-fleet/agent/` 凭据；核对新 CA 后停止 `kube-fleet-node`、清理该目录并重新引导 |
| 任务失败并暂停后续队列 | 检查对应节点日志、APT 与镜像仓库；不要直接删除状态或执行 `kubeadm reset` |
| 节点注册中断 | 先核对 Controller 注册状态与 `/etc/kube-fleet/agent/` 凭据，避免自动覆盖 |
| 卸载 reset 报挂载残留或 containerd 容器残留 | 检查 `/run/calico/cgroup` 与 `ctr -n k8s.io containers list`；新版已自动清理 cgroup 挂载与残留容器 |
| `init` 提示已有旧状态 | 停止操作并核查备份；本流程不会覆盖旧 Controller 状态 |

服务异常时可在对应节点重启 `systemctl restart kube-fleet-node`，或在 master1 重启 `systemctl restart kube-fleet-controller`。同一节点只运行一个 Agent 服务。

## 变更边界

- 控制平面节点在 `cluster.yaml` 的 `nodes` 中预先定义，首节点必须是当前 master1；暂不支持动态新增或移除控制平面。
- 默认 API `endpoint` 与 `tlsHost` 指向 master1，生产 HA 需前置稳定负载均衡地址并纳入证书 SAN。
- 卸载前备份 etcd 与业务数据，按 [卸载与还原](uninstall.md) 执行。
