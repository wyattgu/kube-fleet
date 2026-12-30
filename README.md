# controller

Go 编写的 Debian Kubernetes 安装、验收与卸载工具（Go 1.23+）。**单一 `controller` 二进制承担两种角色**：首个控制平面以 `controller serve` 运行 Controller，每个节点以 `controller node` 运行 Agent；两者经私有 CA 的 HTTPS/mTLS 完成引导、注册与任务下发，运维机无需 SSH/SCP 到节点。

配置与状态目录保持 `/etc/kube-fleet`，系统服务名为 `kube-fleet-controller.service` 和 `kube-fleet-node.service`，二进制安装路径为 `/usr/local/bin/controller`。

## 命令一览

| 命令 | 运行位置 | 说明 |
| --- | --- | --- |
| `controller flight` | master1 / 节点 | 检查 Debian、root、架构、磁盘、Swap、基础命令、网络与已有配置 |
| `controller generate` | master1 | 生成可编辑的 `cluster.yaml`、CNI values 与 systemd 单元模板（`--network calico\|cilium`，默认 calico，不覆盖已有文件） |
| `controller init` | master1 | 准备 Helm/Chart、创建 Controller CA、启动服务、生成节点专属引导文件并提交安装任务 |
| `controller node` | 各节点 | 注册 mTLS 客户端证书并轮询执行任务（由 `kube-fleet-node.service` 调用） |
| `controller watch` | master1 | 持续查看任务队列与 Kubernetes 节点列表 |
| `controller status` | master1 | 安装后分级验收检测，输出文本或 `--json` 状态报告，FAIL 时非零退出 |
| `controller uninstall` | master1 | 预演或提交集群卸载（需 `--mode` 与 `--confirm`） |
| `controller cancel-uninstall` | master1 | 在 reset 派发前取消卸载队列 |
| `controller serve` | 服务内部 | 启动 Controller HTTPS 服务（由 `kube-fleet-controller.service` 调用） |

## 快速开始

在 master1 的 root 终端构建并安装程序：

```bash
go build -o /usr/local/bin/controller ./cmd/controller
controller flight
controller generate --network calico   # 或 --network cilium
```

编辑 `/etc/kube-fleet/cluster.yaml` 补齐节点与网络参数（`podCIDR` 为 Pod 网段唯一权威来源，`init` 会自动同步渲染到 CNI values 文件），再执行：

```bash
controller flight
controller init
```

将 `/etc/kube-fleet/bundles/<name>/cloud-init.yaml` 或 `bootstrap.sh` 通过云平台可信渠道分发给其他节点。节点会主动下载同一二进制、注册证书并拉取任务。在 master1 观察进度并验收：

```bash
controller watch
controller status
controller status --json
```

完整步骤见 [三节点安装](docs/三节点安装.md)，构建与配置字段见 [部署](docs/deployment.md)。

## 文档索引

| 文档 | 内容 |
| --- | --- |
| [三节点安装](docs/三节点安装.md) | 从零安装三节点控制平面的逐步指南 |
| [架构](docs/architecture.md) | 单二进制双角色、通信链路、HTTP API、任务流与设计边界 |
| [部署](docs/deployment.md) | 环境要求、构建与交叉编译、配置字段、Chart 资产与验收 |
| [日常运维](docs/operations.md) | `status` 检查项、日志与关键路径、证书/令牌、故障排查 |
| [卸载与还原](docs/uninstall.md) | 卸载模式、确认串、还原范围与失败处理 |

## 构建与测试

```bash
go build -o /usr/local/bin/controller ./cmd/controller
go test ./...
```

## 设计边界

- `cluster.yaml` 中的控制平面节点预先定义，首节点必须是当前 master1；暂不支持动态增删控制平面。
- 默认 API `endpoint` 与 `tlsHost` 指向 master1 单 IP；生产 HA 需前置稳定负载均衡地址并纳入证书 SAN。
- 三成员 stacked etcd 依赖多数派；卸载前须备份 etcd 与业务数据。
