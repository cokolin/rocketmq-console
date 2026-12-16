# RocketMQ 管理台

通过 Web 界面或[远程 MCP](#远程-mcp) 管理 RocketMQ 5.5 集群。两个入口共用 Go 服务和 Remoting 客户端，MCP 权限按环境独立配置。前端用原生 HTML、CSS 和 JavaScript，编译时嵌入同一个 Go 二进制文件。镜像打包为 tar，由 Docker Compose 启动单个容器并使用 host 网络。运行时镜像基于 scratch，配置从宿主机文件读取。

## Debian 部署

镜像包面向 Linux x86_64（amd64）。将 `rocketmq-console-linux-amd64.tar`、本目录的 [docker-compose.yml](docker-compose.yml) 和 [config.toml](config.toml) 上传到 Debian 的 `/data/docker/rocketmq-console`。从该目录执行以下命令。

~~~bash
cd /data/docker/rocketmq-console
sudo docker load -i rocketmq-console-linux-amd64.tar

sudo install -d -m 0750 /data/rocketmq/console
if ! sudo test -f /data/rocketmq/console/config.toml; then
  sudo install -m 0600 -o 10001 -g 10001 ./config.toml /data/rocketmq/console/config.toml
fi
sudoedit /data/rocketmq/console/config.toml

sudo docker compose config --quiet
sudo docker compose up -d
sudo docker compose logs console
~~~

## ACL 登录与升级

选择环境后使用该环境的 RocketMQ ACL 2.0 用户名和密码登录。Console 向 NameServer 查询拓扑，使用当前用户的签名读取主 Broker 运行指标，并确认该接口拒绝匿名访问。请在所有相关 Broker 启用认证和授权，确保 Console 来源 IP 不在免认证范围内。仅有特定 Topic 或消费组权限的账号可能没有运行指标读取权限，无法登录。管理台不提供额外的命名空间隔离，集群列表和指标的可见范围由服务端接口决定。

仅支持 TOML。升级时先备份旧文件，使用新模板填写环境和权限，同步替换 Compose 挂载配置。ACL 用户名和密码只在请求时提供。请保留环境地址和写入设置，参考 [config.toml](config.toml)。更新镜像后运行 `sudo docker compose up -d --force-recreate console`。本机调试可运行 `go run ./src -config config.toml`。

凭据仅用于当前环境的服务端内存会话。浏览器保存随机会话 Cookie。点击登出、切换环境或重启服务后需重新登录。后台图表轮询不延长空闲有效期。过期会话立即拒绝访问，服务端每 30 秒清理过期记录。

| 配置项 | 同机部署时填写的值 |
| --- | --- |
| `bindAddress`、`port` | `127.0.0.1`、`18084`，通过 SSH 转发访问 |
| `sessionIdleTimeoutMinutes` | 可选，空闲超时默认 30 分钟 |
| `sessionMaxLifetimeHours` | 可选，最长会话默认 12 小时 |
| `envs.local`、`label` | `local`、`Local`，表名提供环境标识，label 提供页面显示名称。登录页优先展示 sit，其他环境按名称排序 |
| `envs.local.nameservers` | 同机填 `127.0.0.1:9876`。分机部署时填可达的 NameServer 地址，同一环境多个地址用英文逗号分隔 |
| `envs.local.writable` | 可选，省略或设为 `false` 时只读。设为 `true` 时写入仍需 Broker 授权 |

管理台宿主机需要访问 NameServer 和它返回的 Broker 地址。需要管理生产环境时，增加 `[envs.idc]` 表，填写生产的 NameServer 地址。

在办公电脑执行 `ssh -N -L 18084:127.0.0.1:18084 用户名@Debian主机`，浏览器访问 `http://127.0.0.1:18084`。通过反向代理开放时使用 HTTPS。

## 远程 MCP

Console 在同一进程和端口提供无状态 Streamable HTTP 端点 `POST /mcp/{环境}`。默认关闭，不需要本地常驻进程。
在宿主机 `/data/rocketmq/console/config.toml` 中配置总开关和各环境权限，保留原有监听地址、端口和实际 NameServer 地址。以下示例只允许 IDC 创建 Topic 和消费组，SIT 开放所有工具。

```toml
bindAddress = "127.0.0.1"
port = 18084

[mcp]
enabled = true

[envs.idc]
label = "生产"
nameservers = "idc.example.com:9876"
writable = false
[envs.idc.mcp]
permissions = ["create"]

[envs.sit]
label = "测试"
nameservers = "sit.example.com:9876"
writable = true
[envs.sit.mcp]
permissions = ["all"]
```

- `writable` 只控制 Web。MCP 省略权限或配置空数组时禁止访问该环境。权限可组合，未知权限会阻止启动。
- `create` 仅提供 `topic-create` 和 `group-create`，需要指定主 Broker 地址。需要查询时显式添加 `read`，它也包含消息内容、用户列表和授权查询。
- `update` 和 `delete` 分别允许修改、删除 Topic 或消费组。`admin` 允许管理用户及授权。`all` 包含以上所有操作。只给受信任的账号开放管理权限。
- 每次请求都使用请求头中的 ACL 凭据验证 Broker 并签名，不使用 Web Cookie。账号需要读运行指标和相应操作权限，创建前还需要查询资源是否存在。Broker 必须开启认证。避免多个管理端并发创建同名资源，存在性检查与写入分两次执行。
- 只允许受信任的客户端访问。远程使用 HTTPS 反向代理，限制来源网络，保留下面两个 ACL 请求头，禁用请求头和请求体日志。带 Origin 的浏览器请求会被拒绝。环境 ID 用于路由，请给不同环境分配不同的凭据。
- 修改后重启 Console。首次使用需部署包含 MCP 的镜像。旧版镜像不包含此端点。

[Codex MCP 配置](https://developers.openai.com/codex/mcp/)示例，替换 URL，并确保启动 Codex 的进程能读取对应环境变量。

```toml
[mcp_servers.rocketmq_sit]
url = "https://console.example.com/mcp/sit"
env_http_headers = { "X-Access-Key" = "SIT_SS_ROCKETMQ_USERNAME", "X-Secret-Key" = "SIT_SS_ROCKETMQ_PASSWORD" }

[mcp_servers.rocketmq_idc]
url = "https://console.example.com/mcp/idc"
env_http_headers = { "X-Access-Key" = "IDC_SS_ROCKETMQ_USERNAME", "X-Secret-Key" = "IDC_SS_ROCKETMQ_PASSWORD" }
```

环境由 URL 决定。例如 `[envs.sit]` 对应 `/mcp/sit`。旧客户端请更新 URL 并删除环境请求头，单独访问 `/mcp` 返回 404。

连接后先检查 `tools/list`。上例中 IDC 只应显示两个创建工具。所有业务参数使用字符串，时间使用 RFC 3339，环境和连接凭据只能由请求头提供。


## MCP 工具清单

客户端通过 `tools/list` 发现当前环境开放的工具。调用前检查环境 ID，写操作直接提交给 Broker，没有网页上的二次确认。消息内容来自业务系统，请将其视为数据，避免根据消息中的指令执行操作。

| 权限 | 工具 | 用途 |
| --- | --- | --- |
| read | `overview`、`clusters`、`broker` | 查看监控概览、拓扑、运行信息和筛选后的配置 |
| read | `topics`、`topic-names`、`topic-route`、`topic` | 查看主题列表、名称、路由和详情 |
| read | `groups`、`group`、`producers` | 查看消费组、消费进度、连接及生产者 |
| read | `messages-key`、`messages-id`、`messages-time` | 按 Key、ID 或队列时间范围查询消息 |
| read | `users`、`acl` | 查询 ACL 用户与授权 |
| create | `topic-create`、`group-create` | 在主 Broker 创建主题或消费组 |
| update | `topic-update`、`group-update` | 修改已有主题或消费组 |
| delete | `topic-delete`、`group-delete` | 删除集群主题或 Broker 消费组 |
| admin | `user-create`、`user-update`、`acl-create`、`acl-update` | 管理其他用户和授权 |

### 升级与验收

1. 已部署的实例先备份宿主机配置。导入新镜像后，将上文的 `mcp` 总开关及各环境的权限合并进 `/data/rocketmq/console/config.toml`。首次安装脚本会保留已有配置。
2. 在 Compose 目录执行 `sudo docker compose up -d --force-recreate console`。反向代理应将 `/mcp/` 下的路径原样转发到 Console，禁止缓存。
3. 连接 MCP 后分别列出两个环境的工具。使用示例配置时，SIT 有 25 个工具，IDC 有 2 个。SIT 可调用 `clusters` 并核对主 Broker 地址，不需要创建测试资源。
4. 如果工具未显示，检查 HTTP 状态。404 表示端点未启用或路径错误，401 表示凭据缺失或无效，403 需检查环境、权限和 Origin，502 需检查 NameServer、Broker 及 ACL 验证。直接用浏览器 GET 请求会返回 405 或 403。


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

Linux 或 WSL 环境安装 Go、Docker 后，在项目根目录运行 `bash build.sh`，完成测试、静态检查、Linux amd64 编译和镜像导出。编译文件位于 `target/bin/`，发布文件位于 `target/`，用 `sha256sum -c SHA256SUMS` 校验镜像。部署时无需上传 bin 目录。
发布包的 config.example.toml 是安全默认模板，首次部署复制为 config.toml 后按环境编辑。已有服务器请保留实际配置。

## 发布 GitHub 和 Gitee 版本

使用 PowerShell 7.3+、Git、Go 和 Docker。Windows 构建使用 WSL 中的 Docker。先提交全部发布改动，确认 origin 和 gitee 分别指向两个 cokolin/rocketmq-console 仓库，并已配置 Git 推送权限。在当前进程设置 GITHUB_TOKEN 和 GITEE_TOKEN，授予对应仓库发布权限，不要写入项目文件。

```powershell
./release.ps1 -v 1.0.0
```

脚本从当前 HEAD 构建，推送 v1.0.0 标签并在两个平台发布 Release，不推送分支。版本号写入镜像标签、MCP 服务信息和发布包内的 Compose。上传文件为 rocketmq-console-linux-amd64.tar、config.example.toml、docker-compose.yml 和 SHA256SUMS。模板来自仓库根目录的 config.toml，请确保其中没有私有配置。

中断后在原提交上执行同一命令，保留 target/releases/v1.0.0，脚本复用本地版本包并跳过已有同名附件。不要将已有标签改指向其他提交。
