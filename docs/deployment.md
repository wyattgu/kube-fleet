# 部署指南

## 入口

| 程序 | 命令 |
| --- | --- |
| controller | init、apply、status |
| agent | enroll、run |

Controller 的 init 会创建状态并在前台运行 HTTPS 服务。服务重启时使用同一份配置即可加载原状态。apply 通过本机受限 Unix socket 下发任务。Agent 通过 mTLS 出站连接 Controller。

## 准备

1. 在 Debian 节点安装 agent 二进制，在控制器主机安装 controller。
2. 复制 examples/cluster.yaml 并修改节点、TLS 主机、监听地址和 API 入口。生产 HA 需提供稳定负载均衡地址。
3. 在首控制平面准备 Helm、固定版本的 CNI Chart 和 values。Calico 示例需包含匹配 Pod CIDR 的配置，以及必要的 control-plane 和 NotReady NoSchedule 容忍。参考 examples/calico-lab-values.yaml。
4. 确认软件仓库、镜像仓库、节点网络和所选端口可达。系统安装需要 root。runtime 拒绝覆盖已有配置。

## 启动与注册

```bash
sudo controller init -f cluster.yaml
```

将状态目录的 ca.crt 和 enrollment/<节点名>.token 通过可信渠道分别分发到节点。核验 CA 指纹。不要分发 ca.key、server.key 或 state.json。

每个节点执行以下命令，替换实际地址和路径。

```bash
sudo agent enroll --server https://10.100.5.109:8443 --ca /root/ca.crt --token-file /root/node.token
sudo agent run
```

注册后安全删除令牌副本。长期运行可使用 systemd。单元位于 deploy，安装二进制和配置到单元指定路径。

## 安装与进度

```bash
sudo controller apply -f cluster.yaml
sudo controller status -f cluster.yaml --watch
```

System 阶段按顺序安装 packages、containerd 和 Kubernetes 软件包。完成后 Cluster 阶段检查依赖，执行 kubeadm、CNI 和健康验证。失败时后续任务暂停。日志可通过 Agent 的 systemd journal 查看。

重复 apply 相同系统配置不会创建重复任务。当前 apply 面向首次安装。修改已应用的配置、恢复部分完成的 init/join 或升级现有集群需要人工处理。保留状态目录和备份，避免直接删除集群数据。

## 权限

状态目录保存高权限密钥，权限应为 0700。Agent 以 root 执行任务。控制器被攻陷会影响全部受管节点。控制平面自动配置 root 的 /root/.kube/config，已有文件保留。Worker 不接收管理员 kubeconfig。

## 已有集群

当前安装流程面向新集群。已有控制器状态需要核对格式和任务状态。升级前备份状态目录、Agent 凭据和集群数据。旧版命令、状态转换及滚动升级暂不提供自动迁移工具。历史测试记录仅用于追溯。
