# 架构

Controller 管理节点注册、持久化任务和执行顺序。Agent 以 root 在本地执行类型化任务，通过 HTTPS/mTLS 出站连接 Controller。

## 目录职责

```text
cmd/
  agent/        节点程序入口
  controller/   控制器程序入口
internal/
  agent/        注册、HTTPS 传输、任务执行与结果重试
  controller/   节点状态、任务调度、证书和管理接口
  system/       Debian APT、containerd、Kubernetes 软件包安装
  cluster/      kubeadm 初始化、加入、CNI 和集群验证
  config/       YAML 读取和配置校验
  protocol/     Controller 与 Agent 共享的数据结构
  kubeconfig/   节点 kubeconfig 安装
  progress/     执行进度日志
```

依赖方向以职责为界。Controller 生成任务，Agent 执行任务。system 和 cluster 分别负责系统准备与集群操作。protocol 保存双方使用的数据结构，config 负责面向用户的配置。

## 安装顺序

1. controller init 加载 YAML 并启动服务。
2. 节点使用一次性令牌注册 Agent。
3. controller apply 提交配置。
4. system 任务安装 APT 包、containerd 和 Kubernetes 软件包。
5. 系统任务全部成功后，cluster 任务执行依赖检查、kubeadm init、CNI、join 和验证。

重复提交相同配置不会重复执行。修改已应用配置暂不支持自动收敛。失败任务需要人工检查和恢复。状态文件及密钥存于受限目录。

## 网络

控制器与 Agent 的连接不依赖 SSH。Kubernetes API、etcd、kubelet 和 CNI 仍需节点间网络连通。跨机房需评估延迟、MTU 和故障域。生产部署需提供稳定的 API 入口。
