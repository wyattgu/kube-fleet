# 架构

`kube-fleet` 提供 flight、generate、init、node 和 watch。Controller 持久化任务并签发节点证书。Agent 通过 HTTPS/mTLS 主动连接 Controller，在节点上以 root 执行类型化任务。

## 目录

- `cmd/kube-fleet` 为统一入口。独立的 `cmd/controller` 和 `cmd/agent` 提供高级管理及已有部署的运维入口。
- `internal/fleet` 负责配置生成、环境检查、引导文件和服务安装。
- `internal/controller` 负责节点、证书、任务和本地管理接口。
- `internal/agent` 负责注册、任务执行和结果上报。
- `internal/system` 负责 Debian 软件、运行时和系统还原。
- `internal/cluster` 负责 kubeadm、CNI、节点验证和清理。
- `internal/config`、`internal/protocol` 分别负责配置和通信数据结构。
- `internal/kubeconfig`、`internal/progress` 负责配置安装和进度日志。

## 流程

generate 创建可编辑配置。init 根据最终拓扑生成 CA 和节点专属引导文件，启动 Controller 并提交任务。node 注册并运行 Agent。系统准备完成后，Controller 顺序下发 kubeadm、CNI 和验证任务。watch 显示任务和节点状态。

## 网络与恢复

Controller 与 Agent 不依赖 SSH。Kubernetes API、etcd、kubelet 和 CNI 仍需节点间网络连通。生产环境需稳定的 API 入口。三成员 stacked etcd 至少需要两个健康成员维持多数派。

备份 etcd、证书和 Controller 状态到独立存储。恢复前核对版本及成员列表，在隔离环境按 [etcd 恢复指南](https://etcd.io/docs/v3.6/op-guide/recovery/) 演练。
