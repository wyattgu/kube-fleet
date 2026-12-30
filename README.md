# kube-fleet

只有两个程序。Controller 管理安装，Agent 在节点上执行任务。日常使用一份 YAML。

## 构建

```bash
go build -o controller ./cmd/controller
go build -o agent ./cmd/agent
go test ./...
```

Linux 部署时按目标架构编译。示例配置位于 [examples/cluster.yaml](examples/cluster.yaml)。

## 使用

在控制器主机启动服务。首次运行会创建状态目录和每个节点的一次性注册令牌。进程保持前台运行。

```bash
sudo controller init -f cluster.yaml
```

通过可信渠道将状态目录中的 ca.crt 和对应节点的 enrollment/<节点名>.token 分发到节点。每台节点注册并启动 Agent。

```bash
sudo agent enroll --server https://10.100.5.109:8443 --ca /root/ca.crt --token-file /root/node.token
sudo agent run
```

节点注册后，在控制器主机执行安装。系统软件、运行时和 Kubernetes 软件包按 YAML 安装，随后自动执行集群引导。

```bash
sudo controller apply -f cluster.yaml
sudo controller status -f cluster.yaml --watch
```

生产部署可使用 deploy 中的 systemd 单元。见 [部署指南](docs/deployment.md)。

## 边界

系统安装需要 root，会修改软件包和内核配置。先在可重建环境验证。API 入口必须稳定可达，示例使用 master1 的非 HA 地址。Chart 和 values 需提前准备并校验。重复 apply 相同配置不会重复安装。修改已应用的系统配置或集群拓扑目前需要人工审查和迁移。

旧版三节点实测见 [历史报告](docs/remote-e2e.md)。新命令与统一 YAML 流程尚未在全新三节点环境完成端到端验证。

## 卸载

生产卸载前请备份 etcd 和持久卷。模式、确认流程与清理范围见 [集群卸载与还原](docs/uninstall.md)。
