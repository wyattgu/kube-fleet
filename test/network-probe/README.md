# Network Probe（跨 namespace 网络链路测试）

用于验证 kube-fleet 安装的 Kubernetes 在 **Calico / Cilium** 下的完整跨 namespace 数据面连通性，同时验证 DNS、Service、NodePort、部署与镜像加载链路。

## 链路

```
client (probe-client ns, 定时)
  └─HTTP─▶ nginx frontend (probe-frontend ns, NodePort 30080)
              └─proxy_pass─▶ golang backend ×3 (probe-backend ns, :8080)
                                └─RESP─▶ redis (probe-redis ns, :6379)
                                          ← value: "kube-fleet-network-probe"
```

请求路径：`GET /api/value` → Nginx 剥离 `/api/` → backend `GET /value` → 跨 ns 查询 Redis `probe:value` → JSON 返回 value、backend Pod/Node、Redis 地址与耗时。

## 组件

| 目录 | 说明 |
| --- | --- |
| `cmd/backend` | Go HTTP API，标准库实现 RESP2 客户端（无第三方依赖）；`/healthz`、`GET/POST /value` |
| `cmd/client` | Go 定时客户端，支持集群内循环与本机 CLI（`-url/-interval/-count/-set-value`） |
| `internal/redisresp` | 极简 RESP2 客户端（AUTH/PING/GET/SET） |
| `oci_pack.py` | 将静态 Linux 二进制打包为单图层 OCI tar（无需 Docker 守护进程或镜像仓库） |
| `build-images.sh` | 交叉编译 amd64 静态二进制并导入所有节点 containerd |
| `chart/` | Helm Chart，创建 4 个 namespace 并部署全套资源 |

## 部署

```bash
cd test/network-probe
./deploy.sh
```

默认面向 `8.217.82.91`（master1）和三节点 `8.217.82.91 8.217.222.92 8.217.206.77`，可用 `KEY`、`MASTER`、`NODES` 环境变量覆盖。

## 验收

集群内定时 client 日志：

```bash
kubectl -n probe-client logs -f deploy/network-probe-client
```

从本机直接访问前端 NodePort（需在云安全组放通 `30080/TCP`）：

```bash
/usr/local/go/bin/go run ./cmd/client \
  -url http://8.217.82.91:30080/api/value -interval 2s -count 5
```

若安全组未放通 30080，可用 SSH 端口转发完成同样的本机闭环（不改动集群与安全组）：

```bash
ssh -i /Users/gus/git/21/ops/tke-docker/init/tke-秘钥/ali/_ack-self-build.pem \
  -L 18080:10.100.5.109:30080 -N root@8.217.82.91
/usr/local/go/bin/go run ./cmd/client \
  -url http://127.0.0.1:18080/api/value -interval 2s -count 5
```

手工写入新 value 后观察 client 返回：

```bash
/usr/local/go/bin/go run ./cmd/client \
  -url http://8.217.82.91:30080/api/value -set-value "cilium-ok-2026"
```

## Calico / Cilium 对比测试

1. 在 CNI=A 的集群执行 `./deploy.sh`，记录 `controller status` 与 client 日志。
2. 卸载：`ssh root@<master1> 'helm uninstall network-probe'`（命名空间保留，便于观察；如需彻底删除可 `kubectl delete ns probe-redis probe-backend probe-frontend probe-client`）。
3. 切换 CNI 重建集群（`controller uninstall --mode full --confirm ...` → `controller generate --network calico|cilium` → `controller init` → 引导其他节点）。
4. 再次执行 `./deploy.sh`，对比 client 成功率、耗时与 `controller status`。

## 清理

```bash
ssh root@<master1> 'helm uninstall network-probe'
kubectl delete ns probe-redis probe-backend probe-frontend probe-client
```
