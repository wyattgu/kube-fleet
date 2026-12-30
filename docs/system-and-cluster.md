# 系统与集群阶段

统一使用 controller apply -f cluster.yaml。system 配置定义 Debian 包、containerd 和 Kubernetes 软件包。cluster 配置定义 kubeadm、CNI 和节点拓扑。内部任务队列保持独立，系统任务成功后才开始集群任务。详见 [部署指南](deployment.md)。
