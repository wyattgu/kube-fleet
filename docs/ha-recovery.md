# 高可用与备份

生产部署应先提供稳定的 API 负载均衡地址，并配置 cluster.endpoint。示例使用 master1 私网地址，入口不具备 HA。三个 stacked etcd 成员需要至少两个成员维持多数派。

etcd 快照、证书与控制器状态应备份到独立存储。恢复前核对 etcd 版本、成员列表和证书，并按对应版本官方恢复指南在隔离环境演练。当前两个程序不提供自动恢复或升级命令。

参考 [Kubernetes HA 指南](https://kubernetes.io/docs/setup/production-environment/tools/kubeadm/high-availability/) 和 [etcd 恢复指南](https://etcd.io/docs/v3.6/op-guide/recovery/)。
