# 历史记录：旧版三节点安装与演练

2026-12-30 在用户授权后，通过 SSH 安装三台 Debian 13.8 amd64 主机。采用 master1 私网地址 10.100.5.109:6443 作为非 HA API 入口。Controller 绑定 10.100.5.109:8443。三节点均为控制平面及 stacked etcd。

## 结果

| 项目 | 结果 |
| --- | --- |
| Kubernetes | v1.37.4 |
| containerd | 1.7.24 |
| Calico | v3.33.1，VXLAN |
| 三节点 Ready | 通过 |
| Calico、CoreDNS | 可用 |
| Pod 跨节点 HTTP | 9 组通过 |
| Pod DNS、ClusterIP Service | 三节点通过 |
| etcd 三成员健康 | 通过 |
| master3 etcd 中断 | 其余两成员可提交写入 |
| master3 恢复 | 三成员健康检查通过 |

演练停止 master3 kubelet 并向其 etcd 容器发送 SIGTERM。使用 master1 API 创建并删除测试 ConfigMap，随后恢复 kubelet，等待 etcd 重新健康。测试命名空间已删除。未测试 master1 故障或 API 入口漂移，master1 故障会中断当前入口。

## 安装中发现的问题

- APT 公钥在服务的严格 umask 下权限过窄。已修复为 0644。
- Calico 原生 CRD Chart 超过 Helm 发布 Secret 大小限制。已改为 Helm 渲染后 kubectl server-side apply。
- Debian containerd 默认 CNI 路径为 /usr/lib/cni，Calico 使用 /opt/cni/bin。已备份配置并逐节点修复，Go 安装代码已更新。
- 首个节点存在 NotReady 污点，Tigera Operator 初始无法调度。演练中手动补充 NoSchedule 容忍，随后更新 Helm values。参考 examples/calico-lab-values.yaml。

本次任务队列全部成功，安装过程需要上述人工恢复。后续安装应使用包含 NotReady 容忍的 values，并重新验证全新节点的无人值守安装。未执行升级、快照恢复切换、Cilium 或 Flannel 端到端测试。
