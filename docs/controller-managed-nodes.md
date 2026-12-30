# Controller 管理节点

Controller 提供 HTTPS 注册、CA 签发、任务调度和 Agent 二进制下载。Agent 主动连接 Controller，日常节点管理无需 Mac 的 SSH/SCP。节点上报的名称和 IP 均需管理员核准，不能仅凭来源 IP 自动授予 root 管理权限。

## 信任与首次部署

Controller 需要先通过可信镜像、云平台初始化或现有部署系统安装，并准备配置、TLS CA 和 systemd 服务。Agent 首次启动也需要可信渠道提供 Controller CA、短期注册令牌和引导脚本。云初始化用户数据含令牌，请使用云平台的受限访问机制并控制日志及元数据权限。

现有旧版 Agent 不支持下载更新任务。首次升级 Controller 和 Agent 需通过已有可信部署渠道安装本版本。之后可使用下文的 Controller 下发更新。高级管理命令通过 `cmd/controller` 构建的本地工具执行。首次部署请使用 [三节点安装](三节点安装.md) 的统一入口。

## 1. 在 Controller 主机发布 Agent

以下在 Controller 主机的工程目录执行。需要 Go 1.23+，Controller 服务已启动，root 可访问管理 socket。示例使用默认配置路径。

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /root/agent-linux-amd64 ./cmd/agent
controller artifact publish -f /etc/kube-fleet/cluster.yaml --arch amd64 --binary /root/agent-linux-amd64
controller artifact info -f /etc/kube-fleet/cluster.yaml --arch amd64
```

ARM64 使用 GOARCH=arm64 并发布到 --arch arm64。发布文件保存在 Controller 的受限状态目录。发布后不要替换仍在执行更新的版本。

## 2. 生成节点云初始化文件

以下在 Controller 主机执行。替换名称和私网 IP。已有集群可新增 worker。首次建群的控制平面需预先写在 cluster.yaml 的 nodes 中。

```bash
python3 deploy/render-agent-cloud-init.py \
  --config /etc/kube-fleet/cluster.yaml \
  --ca /etc/kube-fleet/controller/ca.crt \
  --server https://10.100.5.109:8443 \
  --name worker1 --ip 10.100.5.120 --arch amd64 \
  --output /root/worker1-cloud-init.yaml
```

生成的文件包含 30 分钟有效的令牌和固定的二进制 SHA256。通过云平台可信的用户数据渠道注入新 Debian 实例。引导服务下载并校验 Agent，生成本地私钥和 CSR，等待审批。多网卡节点建议显式指定 IP。也可使用 --ip auto，Agent 会选择访问 Controller 的本地路由地址。

## 3. 审批与加入

在 Controller 主机查看待审批信息，核对云平台实例身份和私网地址。将 ID 替换为 pending 输出中的值。

```bash
controller node pending -f /etc/kube-fleet/cluster.yaml
controller node approve -f /etc/kube-fleet/cluster.yaml \
  --id '<注册ID>' --name worker1 --ip 10.100.5.120 --role worker
controller node list -f /etc/kube-fleet/cluster.yaml
controller status -f /etc/kube-fleet/cluster.yaml --watch
```

Controller 签发 Agent 客户端证书。Agent 取得证书后启动，Controller 下发系统安装、检查和 kubeadm join 任务。加入 token 由首控制平面按需生成。Agent 不上传私钥。现有节点初次注册时，审批的角色必须与预配置一致。

动态新增控制平面暂不支持。控制平面变更涉及 etcd 仲裁和证书上传，需要单独规划。注册令牌仅用于申请证书，不自动批准。令牌过期时重新生成用户数据并通过可信渠道更新引导凭据。

## 4. 移除动态 worker

先确认业务迁移和本地数据备份。命令将 drain，删除 emptyDir 数据，执行该节点的 kubeadm reset，再删除 Kubernetes Node 并撤销 Agent 访问。仅支持通过此流程新增的 worker。

```bash
controller node remove -f /etc/kube-fleet/cluster.yaml \
  --name worker1 --confirm 'DELETE:worker1'
controller status -f /etc/kube-fleet/cluster.yaml --watch
```

节点重置会清理专用 Kubernetes 目录。宿主机网络残留和持久卷仍需按卸载文档复核。任务失败会暂停后续操作，需检查现场。已移除的节点名保留记录，避免旧证书重新获得权限。

## 5. 更新 Agent

先构建并发布新 Agent，再按节点执行。命令中的 SHA256 使用 artifact info 返回的值。

```bash
controller artifact info -f /etc/kube-fleet/cluster.yaml --arch amd64
HASH='<发布的SHA256>'
controller agent rollout -f /etc/kube-fleet/cluster.yaml \
  --node worker1 --arch amd64 --sha256 "$HASH" \
  --confirm "ROLLOUT:worker1:$HASH"
controller status -f /etc/kube-fleet/cluster.yaml --watch
```

Agent 通过 mTLS 下载并验证 SHA256、ELF 架构，原子替换 /usr/local/bin/agent。结果上报后重启 kube-fleet-agent 服务。逐节点验证更新结果。此功能不更新 Controller 本身。服务名或二进制路径与 deploy 中定义不一致时需先调整部署。

## 令牌管理

```bash
controller bootstrap-token create -f /etc/kube-fleet/cluster.yaml --ttl 30m
controller bootstrap-token revoke -f /etc/kube-fleet/cluster.yaml --token-file /root/bootstrap-token
```

create 输出含明文令牌，请重定向到权限为 0600 的受限文件或使用云平台密钥服务。revoke 阻止该令牌继续注册，不撤销已签发的 Agent 证书。注销动态 worker 会阻止该节点继续访问 Controller。

## 手动引导

如已有可信的文件分发机制，可安装 Agent 后执行以下命令。注册会等待审批。

```bash
sudo agent register --server https://10.100.5.109:8443 \
  --ca /root/controller-ca.crt --token-file /root/bootstrap-token \
  --name worker1 --ip auto
sudo agent run
```

长期运行使用 deploy/agent.service。云初始化脚本会自动安装服务并启动。若 Agent 证书丢失或过期，需要人工核查节点身份并恢复凭据。Controller 管理接口仅通过本机受限 Unix socket 使用。
