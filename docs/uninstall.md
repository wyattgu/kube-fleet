# 集群卸载与还原

卸载会永久删除 Kubernetes 和本地 stacked etcd 数据。先验证 etcd 快照、持久卷及业务备份。所有节点须为该集群专用，Controller 和 Agent 在任务完成前须在线。

## 模式

| 模式 | 范围 |
| --- | --- |
| `full` | 清理集群，移除本工具新装的核心软件和受管配置，恢复已记录的 sysctl。需要安装前快照。 |
| `cluster` | 仅清理集群，保留系统软件。需要安装前快照。 |
| `legacy-cluster` | 无快照的旧集群专用节点清理。保留系统软件，需人工确认目录无其他业务数据。 |

full 保留用户指定的 APT 包和共享依赖，无法还原整个 Debian。预先存在的核心软件、受管配置、containerd 数据或其他 namespace 会阻止 full。快照位于 `/var/lib/kube-fleet/install-state.json`。

## 执行

卸载使用 Controller 管理 CLI。在 master1 工程根目录构建该工具。

```bash
go build -o /usr/local/bin/controller ./cmd/controller
controller uninstall -f /etc/kube-fleet/cluster.yaml --mode full
```

上一步仅显示计划。确认备份和目标节点后，使用输出中的确认串提交。三节点示例使用以下命令。

```bash
controller uninstall -f /etc/kube-fleet/cluster.yaml --mode full \
  --confirm 'DELETE:10.100.5.109:6443:full'
controller status -f /etc/kube-fleet/cluster.yaml --watch
```

无快照旧集群选择 `legacy-cluster`，确认串中的模式也需对应修改。

## 失败与清理

控制器先检查所有节点，再依次处理 worker、其他控制平面和首个控制平面。失败会暂停队列。仅在 reset 尚未派发且没有任务运行时允许取消检查队列。

```bash
controller cancel-uninstall -f /etc/kube-fleet/cluster.yaml --confirm 'CANCEL:10.100.5.109:6443'
```

已开始 reset 后需检查现场，不能直接取消或重复执行。节点日志使用本机 `journalctl -u kube-fleet-node`，旧部署使用 `kube-fleet-agent`。

任务全部成功并归档受限状态和日志后，在各节点的可信控制台停止节点服务。

```bash
systemctl disable --now kube-fleet-node
```

在 master1 停止 Controller。

```bash
systemctl disable --now kube-fleet-controller
```

kubeadm reset 无法清理所有宿主机网络规则、虚拟接口和持久卷。维护窗口内核查残留，必要时逐节点重启。不要全局清空防火墙或删除业务数据盘。审计完成后按保留策略清理凭据、服务文件和状态目录。状态包含私钥和令牌，归档需加密。
