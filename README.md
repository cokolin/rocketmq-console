# RocketMQ 管理台

后端使用 Go 和标准库 HTTP Server，通过 RocketMQ 5.5.0 Remoting 协议执行管理请求。前端用原生 HTML、CSS 和 JavaScript，编译时嵌入同一个 Go 二进制文件。镜像打包为 tar，由 Docker Compose 启动单个容器并使用 host 网络。运行时镜像基于 scratch，配置从宿主机文件读取。

## Debian 部署

镜像包面向 Linux x86_64（amd64）。将 `rocketmq-console-linux-amd64.tar`、本目录的 [docker-compose.yml](docker-compose.yml) 和 [config.json](config.json) 上传到 Debian 的 `/data/docker/rocketmq-console`。从该目录执行以下命令。

~~~bash
cd /data/docker/rocketmq-console
sudo docker load -i rocketmq-console-linux-amd64.tar

sudo install -d -m 0750 /data/rocketmq/console
if ! sudo test -f /data/rocketmq/console/config.json; then
  sudo install -m 0600 -o 10001 -g 10001 ./config.json /data/rocketmq/console/config.json
fi
sudoedit /data/rocketmq/console/config.json

sudo docker compose config --quiet
sudo docker compose up -d
sudo docker compose logs console
~~~

## ACL 登录与升级

选择环境后使用该环境的 RocketMQ ACL 2.0 用户名和密码登录。Console 向 NameServer 查询拓扑，使用当前用户的签名读取主 Broker 运行指标，并确认该接口拒绝匿名访问。请在所有相关 Broker 启用认证和授权，确保 Console 来源 IP 不在免认证范围内。仅有特定 Topic 或消费组权限的账号可能没有运行指标读取权限，无法登录。管理台不提供额外的命名空间隔离，集群列表和指标的可见范围由服务端接口决定。

升级时从服务器上的配置删除顶层 `username`、`password` 和环境中的 `accessKey`、`secretKey`。旧凭据字段会被忽略。请保留环境地址和写入设置，参考 [config.json](config.json)。更新镜像后运行 `sudo docker compose up -d --force-recreate console`。本机调试可运行 `go run ./src -config config.json`。

凭据仅用于当前环境的服务端内存会话。浏览器保存随机会话 Cookie。点击登出、切换环境或重启服务后需重新登录。后台图表轮询不延长空闲有效期。过期会话立即拒绝访问，服务端每 30 秒清理过期记录。

| 配置项 | 同机部署时填写的值 |
| --- | --- |
| `bindAddress`、`port` | `127.0.0.1`、`18084`，通过 SSH 转发访问 |
| `sessionIdleTimeoutMinutes` | 可选，空闲超时默认 30 分钟 |
| `sessionMaxLifetimeHours` | 可选，最长会话默认 12 小时 |
| `environments[].id`、`label` | `local`、`Local`，分别是环境标识和页面显示名称 |
| `environments[].nameservers` | 同机填 `127.0.0.1:9876`。分机部署时填可达的 NameServer 地址，同一环境多个地址用英文逗号分隔 |
| `environments[].writable` | 可选，省略或设为 `false` 时只读。设为 `true` 时写入仍需 Broker 授权 |

管理台宿主机需要访问 NameServer 和它返回的 Broker 地址。需要管理生产环境时，在 `environments` 增加一条独立记录，填写生产的 NameServer 地址。

在办公电脑执行 `ssh -N -L 18084:127.0.0.1:18084 用户名@Debian主机`，浏览器访问 `http://127.0.0.1:18084`。通过反向代理开放时使用 HTTPS。

## 操作范围

| 页面 | 操作范围 |
| --- | --- |
| 首页 | 主 Broker 写入和投递 TPS、今日计数、分发积压与失败次数。趋势仅保留当前页面最近 30 分钟内最多 120 次采样，投递数不代表业务 ACK 数 |
| 集群 | 拓扑、Broker 运行指标和常用配置 |
| Topic | 列表、路由、配置、新增、修改和按集群删除。新增和修改每次选择一台主 Broker，支持修改队列数和权限。仅创建时选择消息类型、队列类型和清理策略，缩减队列需二次确认 |
| 消费组 | 按 Broker 查看、新增、修改和删除，查看在线连接、订阅关系、位点和积压。支持顺序消费、优先级因子、超时和重试策略等高级配置，组名不可修改。删除可选择清理位点 |
| 生产者 | 按 Broker 查看在线生产者组和连接 |
| 消息 | 按 Topic 和 Key 或 ID 查询，按 Topic、Broker 名称、队列 ID 和时间范围分页。查询展示属性和消息体的前 8 KiB |
| ACL | 按 Broker 查看 ACL 2.0 用户与授权，新增用户，修改类型、状态、密码，新增或修改授权。当前环境的连接账号及授权只读 |

时间范围查询使用独立的 `rocketmq-console-query` 消费组，每页最多 20 条。先在集群创建该消费组，并为配置的 ACL 账号授予相应 Topic 和消费组读取权限。工具读取指定队列，使用查询返回的位点继续翻页。Topic 路由页可查询 Broker 名称和队列数。按 Key 查询使用 RocketMQ 消息索引。

联调时可使用专用 Topic 和消费组依次验证 CRUD、发一条有 Key 的消息验证三种查询、核对生产者连接，并用临时 ACL 用户验证状态和授权修改。生产环境使用单独配置的 ACL 账号。 [RocketMQ 管理工具](https://rocketmq.apache.org/docs/cli-admin-tool/) · [ACL 2.0](https://rocketmq.apache.org/docs/bestPractice/06access/)

## 本地构建

在项目根目录运行以下命令。生成的镜像标签与 Compose 配置一致。

~~~bash
go test ./...
docker build --platform linux/amd64 -t rocketmq-console:1.0.0 .
docker save -o rocketmq-console-linux-amd64.tar rocketmq-console:1.0.0
~~~
