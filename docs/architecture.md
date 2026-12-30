# 架构

`controller` 是单一二进制的统一入口，同时包含 Controller 与节点 Agent 两个角色：首个控制平面运行 `controller serve`，每个节点运行 `controller node`。两者通过私有 CA 的 HTTPS/mTLS 通信，节点主动连接 Controller 拉取任务，运维机不直接 SSH 到节点安装。程序安装到 `/usr/local/bin/controller`，配置与状态目录为 `/etc/kube-fleet`，服务名为 `kube-fleet-controller.service` 与 `kube-fleet-node.service`。

## 模块与目录

| 目录 | 职责 |
| --- | --- |
| `cmd/controller` | 唯一命令入口：`flight`、`generate`、`init`、`node`、`watch`、`status`、`uninstall`、`cancel-uninstall`，以及服务内部 `serve` |
| `internal/fleet` | 配置生成、CNI 资产准备与 values 渲染、环境检查、引导文件渲染与下载脚本、服务安装、安装后状态检测、卸载命令 |
| `internal/controller` | HTTPS 服务、CA 与证书签发、节点注册与任务状态、root 权限 `admin.sock` 管理接口、卸载队列 |
| `internal/agent` | 节点注册、mTLS 传输、证书续期、任务轮询与结果上报 |
| `internal/system` | Debian APT 源、containerd、内核模块与 sysctl、安装前快照与系统还原 |
| `internal/cluster` | kubeadm init/join、CNI（Helm）安装、节点验证、卸载预检与 reset |
| `internal/config`、`internal/protocol` | 配置加载与校验、通信数据结构 |
| `internal/kubeconfig`、`internal/progress` | kubeconfig 安装与进度日志 |

## 引导与通信

```
master1 (Controller, HTTPS/mTLS :8443)
  │ init: CA + 服务端证书 + 24h 下载令牌 + 每节点一次性注册令牌 + 发布自身二进制
  │ 生成 bundles/<name>/{cloud-init.yaml,bootstrap.sh,node.yaml,ca.crt,node.token}
  ▼
master2/3 bootstrap.sh ──GET /bootstrap/fleet?arch=amd64──▶ 下载二进制并校验 SHA256
  │ 安装 /usr/local/bin/controller，启动 kube-fleet-node.service
  ▼
POST /enroll (node.token + ECDSA P-256 CSR) ──▶ 签发 1 年客户端证书 (CN=节点名)
  │ 凭据保存在 /etc/kube-fleet/agent/
  ▼
GET /task ──▶ 本地执行 system-install / check / init / network / join / verify ──▶ POST /result
```

1. `controller init` 检查 `/etc/kube-fleet/fleet-managed` 标记与既有状态，准备 Helm 与所选 CNI（Calico 或 Cilium）的 Chart，按 `cluster.yaml` 渲染 CNI values 中的 Pod 网段与 Cilium `kubeProxyReplacement`，创建 Controller CA 与服务端证书，启动 `kube-fleet-controller.service`（监听 `cfg.Listen`，默认 `10.100.5.109:8443`），把自身二进制发布到 `/publish-fleet`。
2. `init` 为每个节点生成 `bundles/<name>/`：`cloud-init.yaml`、`bootstrap.sh`、`node.yaml`、`ca.crt`、`node.token`。引导脚本用下载令牌从 `GET /bootstrap/fleet?arch=amd64` 获取同一二进制、校验 SHA256 后启动 `kube-fleet-node.service`（`controller node`）。master1 本机直接写入 `/etc/kube-fleet/node.yaml` 等凭据并启动节点服务。
3. `controller node` 用本地生成的 ECDSA P-256 私钥与 CSR 调用 `POST /enroll`；Controller 校验节点注册令牌后签发 1 年客户端证书（CN 为节点名）并作废该令牌，凭据保存在 `/etc/kube-fleet/agent/`。
4. Agent 每 5 秒循环 `GET /task`、`POST /result`；证书到期前 48 小时通过 `POST /renew` 自动续期。Controller 按证书 CN 识别身份，只下发该节点的 pending 任务；任务队列按序推进，失败时暂停后续任务。

### HTTP 端点

| 通道 | 端点 | 用途 |
| --- | --- | --- |
| 公共引导 | `GET /bootstrap/fleet?arch=<arch>` | 凭 24h Bearer 下载令牌获取 `controller` 二进制 |
| 公共注册 | `POST /enroll` | 凭一次性节点令牌提交 CSR，换取 1 年客户端证书 |
| 节点 mTLS | `GET /task`、`POST /result` | 拉取本节点任务、上报执行结果 |
| 节点 mTLS | `POST /renew`、`GET /artifact/agent` | 客户端证书续期、受管产物下载 |
| 本机 socket | `admin.sock`（`/apply`、`/publish-fleet`、`/bootstrap-token`、`/nodes`、`/uninstall`、`/cancel-uninstall` 等） | 仅 root 访问的本地管理接口，`controller init/status` 的辅助通道 |

### 状态持久化

| 文件 | 内容 |
| --- | --- |
| `/etc/kube-fleet/controller/ca.crt`、`server.crt`、`server.key` | Controller 私有 CA 与服务端证书（`CN=tlsHost`） |
| `/etc/kube-fleet/controller/state.json` | 集群规格、节点注册与令牌、CAHash、`systemJobs`/`jobs`/`uninstallJobs` |
| `/etc/kube-fleet/controller/admin.sock` | 本机 Unix socket 管理接口 |
| `/etc/kube-fleet/fleet-managed` | 本流程管理标记，防止误覆盖旧版状态 |
| `/var/lib/kube-fleet/install-state.json` | 安装前系统快照，供 `full`/`cluster` 模式还原 |

## 任务流

`system-install`（APT、containerd、kubelet/kubeadm）→ `check` → master1 `init`（`kubeadm init --upload-certs`，产出 CAHash、join token 与 certificate-key；`replaceProxy=true` 时跳过 kube-proxy）→ master1 `network`（Helm 安装 Calico 或 Cilium，使用 `init` 渲染的 values）→ 其他控制平面 `join`（`kubeadm join --control-plane --certificate-key`）→ master1 `verify`（等待节点 Ready 与 CoreDNS 就绪）。

每个任务状态为 `pending` → `running` → `succeeded` / `failed`；`controller watch` 展示任务状态与 `kubectl get nodes -o wide`，`controller status` 在安装完成后做全量验收。

## 网络与端口

| 用途 | 端口 | 范围 |
| --- | --- | --- |
| Controller HTTPS（引导下载、注册、任务） | TCP 8443 | 节点 → master1 |
| Kubernetes API / kubeadm join | TCP 6443 | 节点间，生产由稳定 LB 提供 |
| stacked etcd 客户端 / 对等 | TCP 2379 / 2380 | 控制平面之间 |
| kubelet | TCP 10250 | 控制平面与节点 |
| Calico VXLAN | UDP 4789 | 节点间 |

## 设计边界

- API `endpoint` 与 `tlsHost` 默认为 master1 私网 IP；生产 HA 需前置稳定负载均衡地址，并将其纳入 TLS SAN。
- 控制平面节点在 `cluster.yaml` 的 `nodes` 中预先定义，首节点必须是当前 master1；暂不支持动态新增或移除控制平面。
- 三成员 stacked etcd 至少需要两个健康成员维持多数派；备份 etcd、证书和 Controller 状态到独立存储，恢复前在隔离环境按 [etcd 恢复指南](https://etcd.io/docs/v3.6/op-guide/recovery/) 演练。
- 更换 Controller CA 或重建集群时，节点侧 `/etc/kube-fleet/agent/` 的旧凭据不会被自动覆盖，需先核对并清理后再重新引导。
