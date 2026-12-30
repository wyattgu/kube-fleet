# 集群卸载与还原

卸载会永久删除节点上的 Kubernetes 状态，包括本地 stacked etcd 数据。先完成并验证 etcd 快照、持久卷和外部数据备份。所有节点须为该集群专用。此功能仅支持安装任务全部成功、Agent 在线的集群。控制器和 Agent 在卸载期间必须保持运行。

## 选择模式

| 模式 | 用途 |
| --- | --- |
| `full` | 新安装且有安装前快照时，清理集群并移除本工具新装的 kubelet、kubeadm、kubectl、containerd 和管理配置，恢复已记录的 sysctl。 |
| `cluster` | 有安装前快照时仅清理集群，保留系统软件和 containerd。 |
| `legacy-cluster` | 旧版安装无快照时清理专用节点的集群目录，保留系统软件。需确认相关目录没有其他集群或业务数据。 |

`full` 不回滚整个 Debian。用户自行指定的 APT 包及共享依赖保留。预先存在的核心软件、受管配置或 containerd 数据会阻止 full。存在其他 containerd namespace 或 APT 将移除无关包时也会拒绝。安装前快照位于 `/var/lib/kube-fleet/install-state.json`，仅首次执行新版本安装任务时生成。给旧节点升级程序不会补造快照。

## 已安装的三节点集群

以下命令在 Mac 执行。先备份集群和确认业务已迁移，再升级管理程序。脚本检查安装任务状态，保留原有状态目录。

```bash
cd /Users/gus/git/21/atlas/kube-fleet
bash docs/scripts/06-upgrade-management.sh
```

查看清理计划，不执行卸载。

```bash
bash docs/scripts/07-uninstall.sh legacy-cluster
```

确认各节点均可销毁后执行。输入屏幕显示的完整确认串。

```bash
bash docs/scripts/07-uninstall.sh legacy-cluster --execute
```

新版本安装的集群可将上面的模式替换为 `full` 或 `cluster`。也可直接在 master1 执行 `controller uninstall -f /etc/kube-fleet/cluster.yaml --mode full` 查看计划，添加对应的 `--confirm` 确认串才会提交。

## 旧预检失败后的处理

升级管理程序后，重新提交卸载会自动替换已失败的预检队列。仅当没有任务运行且所有 reset 和 restore 均未派发时允许替换。已开始的破坏性任务不能重复提交。

旧版预检错误地要求所有控制平面使用同一个 API 地址和 kubeconfig 用户别名。修复版校验集群 CA 指纹和 kubelet 客户端证书身份，并支持节点本地 API 地址。升级脚本允许失败且尚未派发 reset 的预检队列。Mac 需有 python3 用于检查状态。

## 执行与观察

控制器先对全部节点进行身份和条件检查。检查全部通过后，先处理 worker，再逆序处理其他 control-plane，首个 control-plane 最后处理。full 随后逐节点还原系统。失败会停止队列，已完成的步骤不会自动回滚。任何节点失败后先检查状态和日志，勿重复提交。

```bash
bash docs/scripts/02-watch-status.sh
```

```bash
bash docs/scripts/03-watch-agent-logs.sh
```

任务失败或节点失联时，记录最后成功的节点，检查该节点的 kubelet、containerd、etcd 和挂载状态。当前版本不提供自动重试或恢复命令。卸载检查失败时尚未开始 reset。确认没有运行中的任务后，可取消检查队列，修复问题后重新提交。不要直接清除控制器状态。

在 master1 执行以下命令可取消尚未进入 reset 的队列。

```bash
controller cancel-uninstall -f /etc/kube-fleet/cluster.yaml --confirm 'CANCEL:10.100.5.109:6443'
```

已开始 reset 后禁止取消。

## 清理范围与复核

集群清理执行 kubeadm reset，删除专用节点的 /etc/kubernetes、/var/lib/kubelet、/var/lib/etcd、CNI 和 Calico 目录。仍有挂载时拒绝递归删除。仅在 root kubeconfig 与原 admin.conf 相同且未记录为预先存在时删除该文件。旧版模式没有快照，需人工核对保留的文件。

kubeadm reset 不清理所有宿主机网络规则、虚拟接口或持久卷。不要全局清空 iptables、nftables 或删除业务数据盘。维护窗口内审查网络规则和持久卷，必要时逐节点重启并复核网络。对持久化防火墙规则需由运维按节点配置清理。系统还原不卸载已加载内核模块，也不恢复全部 APT 依赖和软件版本。

卸载任务全部成功后，先归档受限的 Controller 状态及日志，确认不再需要管理通信，再停止并禁用服务。以下命令在 Mac 执行，保留状态目录供审计。

```bash
KEY='/Users/gus/git/21/ops/tke-docker/init/tke-秘钥/ali/_ack-self-build.pem'
for IP in 8.217.82.91 8.217.222.92 8.217.206.77; do
  ssh -i "$KEY" "root@$IP" 'systemctl disable --now kube-fleet-agent'
done
ssh -i "$KEY" root@8.217.82.91 'systemctl disable --now kube-fleet-controller'
```

核对服务单元、二进制、Agent 凭据和 Controller 状态后按本地保留策略清理。状态包含私钥和令牌，归档需加密。再次安装前检查残留目录、网络与软件包，并确保已有备份。
