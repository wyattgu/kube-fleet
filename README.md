# kube-fleet

Go 编写的 Debian Kubernetes 安装与节点管理工具。

## 快速开始

在 master1 安装 `kube-fleet` 后执行。

```bash
kube-fleet flight
kube-fleet generate
```

编辑 `/etc/kube-fleet/cluster.yaml` 和网络配置，然后执行。

```bash
kube-fleet flight
kube-fleet init
kube-fleet watch
```

init 生成其他节点的引导文件。通过可信渠道分发后，各节点运行 `kube-fleet node`，云初始化会自动启动该服务。

## 文档

- [逐步安装指南](docs/三节点安装.md)
- [Controller 管理节点](docs/controller-managed-nodes.md)
- [卸载与还原](docs/uninstall.md)
- [架构](docs/architecture.md)

## 构建

```bash
go build -o kube-fleet ./cmd/kube-fleet
go test ./...
```

动态 Worker 管理及旧版 CLI 的说明见 Controller 管理节点文档。控制平面变更需规划 etcd 仲裁。生产 API 高可用入口需单独配置。
