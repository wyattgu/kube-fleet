# 集群卸载与还原

卸载会永久删除 Kubernetes 和本地 stacked etcd 数据。执行前须验证 etcd 快照、持久卷及业务备份。所有节点须为该集群专用，Controller 和节点 Agent 在任务完成前须在线，且安装任务必须全部 `succeeded`。

## 模式

| 模式 | 范围 | 任务队列 |
| --- | --- | --- |
| `full` | 清理集群，移除本工具新装的核心软件和受管配置，恢复已记录的 sysctl；需要安装前快照 | `uninstall-check` → `uninstall-reset` → `uninstall-restore`（每节点） |
| `cluster` | 仅清理集群，保留系统软件；需要安装前快照 | `uninstall-check` → `uninstall-reset`（每节点） |
| `legacy-cluster` | 无快照的旧集群专用节点清理；保留系统软件，须人工确认目录无其他业务数据 | `uninstall-check` → `uninstall-reset`（每节点） |

- `full` 保留用户指定的 APT 包和共享依赖，无法还原整个 Debian；预先存在的核心软件、受管配置、containerd 数据或其他 namespace 会阻止 full 还原。
- 安装前快照位于 `/var/lib/kube-fleet/install-state.json`，受管路径包括 `/etc/containerd/config.toml`、`/etc/sysctl.d/90-kube-fleet.conf`、`/etc/modules-load.d/kube-fleet.conf`、`/etc/apt/keyrings/kube-fleet.gpg`、`/etc/apt/sources.list.d/kube-fleet.list` 与 `/root/.kube/config`。
- 重置顺序为「先 worker，再按倒序处理控制平面」，保证首个控制平面与 API 入口最后才被清理。三节点示例顺序为 `master3 → master2 → master1`。

## 执行

在 master1 使用统一入口查看卸载计划（不产生破坏性操作）：

```bash
controller uninstall --mode full
```

输出模式、API 地址与节点重置顺序，并给出确认串 `DELETE:<endpoint>:<mode>`。确认备份和目标节点后提交，并用 `watch` 或 `status` 跟踪进度：

```bash
controller uninstall --mode full --confirm 'DELETE:10.100.5.109:6443:full'
controller watch
controller status
```

无快照旧集群选择 `legacy-cluster`，确认串中的模式也需对应修改。`controller status` 的 `Uninstall state` 项显示还原任务完成情况。

## 失败与取消

- 所有节点先做 `uninstall-check`：核对 API endpoint、集群 CA 指纹与 kubelet 客户端证书身份，并按模式检查还原前置条件。
- 失败会暂停队列。仅在 reset 尚未派发且没有任务运行时允许取消检查队列：

```bash
controller cancel-uninstall --confirm 'CANCEL:10.100.5.109:6443'
```

- 若仅预检失败且未派发 reset，修正现场后可重新提交同一模式。已开始 reset 后需检查现场，不能直接取消或重复执行。
- `uninstall-reset` 会停止 kubelet、执行 `kubeadm reset`、清理 `k8s.io` namespace 残留容器与 CNI 挂载，再删除 `/etc/kubernetes`、`/var/lib/kubelet`、`/var/lib/etcd`、`/etc/cni/net.d`、`/var/lib/cni`、`/var/lib/calico`、`/run/calico`、`/run/flannel`、`/var/lib/cilium`、`/run/cilium` 等目录。节点日志使用 `journalctl -u kube-fleet-node`。

## 收尾

任务全部成功并归档受限状态和日志后，在各节点的可信控制台停止节点服务：

```bash
systemctl disable --now kube-fleet-node
```

在 master1 停止 Controller：

```bash
systemctl disable --now kube-fleet-controller
```

kubeadm reset 无法清理所有宿主机网络规则、虚拟接口和持久卷。维护窗口内核查残留，必要时逐节点重启。不要全局清空防火墙或删除业务数据盘。审计完成后按保留策略清理凭据、服务文件和状态目录；状态包含私钥和令牌，归档需加密。
