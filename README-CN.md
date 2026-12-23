# RocketMQ 管理台

[English](README.md) · 简体中文

通过浏览器或 MCP 客户端管理 RocketMQ 5.5 集群。Web 界面和可选的 MCP 端点共用一个 Go 服务，通过 Remoting 协议访问 NameServer 和 Broker。

## 界面语言

登录页和控制台首次访问默认英文。点击右上角的 **简体中文** 或 **English** 切换语言。切换会重新加载页面，请先完成编辑。当前浏览器通过 `rmq_lang` Cookie 保存语言偏好一年，登出后仍有效。环境名、资源名称、消息内容及 Broker 原始数据保持原文。语言选择不影响 MCP 或 API 返回值。

## Linux amd64 部署

从 [GitHub Releases](https://github.com/cokolin/rocketmq-console/releases) 下载四个附件，放到 Docker 宿主机的同一目录，在该目录执行下列命令。已有配置文件会保留。

~~~bash
sudo install -d -m 0750 /data/docker/rocketmq-console
sha256sum -c SHA256SUMS
sudo docker load -i rocketmq-console-linux-amd64.tar
if ! sudo test -e config.toml; then
  sudo install -m 0600 -o 10001 -g 10001 config.example.toml config.toml
fi
sudo -e config.toml
sudo docker compose config --quiet
sudo docker compose up -d --force-recreate console
sudo docker compose logs --tail 30 console
~~~

在宿主机打开[管理台](http://127.0.0.1:18084)。[Compose](docker-compose.yml) 使用 host 网络，默认只监听回环地址。远程访问时请配置 HTTPS 反向代理，限制来源网络，并禁止记录凭据和请求体。

## 连接集群

编辑 `docker-compose.yml` 同目录下的 `config.toml`，执行 `sudo docker compose up -d --force-recreate console` 使配置生效。确保 UID 10001 可读取该文件，宿主机能访问 NameServer 及其返回的 Broker 地址。

1. 所有 Broker 均需开启认证和授权。在登录页选择环境，填写该环境的 RocketMQ ACL 2.0 用户名和密码。
2. 账号需要读取主 Broker 运行指标的权限。管理台会验证签名请求成功且匿名请求被拒绝。登录失败时请检查来源 IP 是否被免除认证。
3. 按需授予资源权限，不同环境使用独立凭据。

[默认配置](config.toml) 关闭 MCP 和 Web 写入。下例开启 MCP，测试环境开放所有工具，生产环境仅开放查询。请替换示例地址，多个 NameServer 用英文逗号分隔。

~~~toml
bindAddress = "127.0.0.1"
port = 18084
sessionIdleTimeoutMinutes = 30
sessionMaxLifetimeHours = 12

[mcp]
enabled = true

[envs.test]
label = "Test"
nameservers = "test.example.com:9876"
writable = true

[envs.test.mcp]
permissions = ["all"]

[envs.prod]
label = "Production"
nameservers = "prod.example.com:9876"
writable = false

[envs.prod.mcp]
permissions = ["read"]
~~~

表名指定环境，`writable` 只控制 Web 写入。两个入口均受 Broker ACL 约束。Web 会话默认空闲 30 分钟或达到 12 小时后过期，登出立即结束会话。

## Web 功能

- 首页按集群或 Topic 显示吞吐量，Broker 汇总窗口从 10 秒到 24 小时，Topic 窗口为 1 分钟、1 小时和 24 小时。较长窗口使用 Broker 定期汇总。趋势可查看当前页采样的最近 5、15、30 或 60 分钟。消费堆积按 Broker、Topic 和消费组展示，速度使用约 1 分钟的写入和投递计数，投递计数与业务 ACK 分开。集群页可查看 Broker 配置、分发积压和失败次数。
- 查看 Topic 路由，在主 Broker 创建 Topic、调整队列数和权限，或按集群删除 Topic。消息类型、队列类型和清理策略仅在创建时设置。
- 查看生产者连接、消费组订阅、位点和积压。可调整顺序消费、重试、超时和优先级。删除消费组时可选择清理位点。
- 按 Topic 和 Key、ID 或队列时间范围查询消息。界面显示属性和消息体前 8 KiB。时间查询需预先创建 `rocketmq-console-query` 消费组并授予相应消费组和 Topic 的读取权限。每页最多 20 条，使用返回的位点继续翻页。
- 管理 ACL 用户和授权。当前连接账号及其授权禁止修改。

## 重置指定 Topic 的消费位点

1. 停止消费组的客户端，包括 gRPC SimpleConsumer，等待 Broker 报告离线。在**消费组**列表下方查看消费详情，点击消费进度中的 Topic 名称，在弹窗中预览重置。没有位点记录时，点击**选择其他 Topic**从当前集群选择。
2. 选择最新、最早可用或指定时间。高级选项可选单个 Broker、队列 ID 和确切位点。预览列出主 Broker、当前、最小、最大、目标位点及预计跳过或重放量。没有历史位点的队列显示未知。
3. 核对环境、集群、组和 Topic，输入完整组名并确认。预览在两分钟内有效且只能执行一次。最新使用预览时的队列末尾位点，之后写入的消息仍可被消费。等待回读完成再启动消费者。

执行要求环境为 `writable = true`，目标主 Broker 为 RocketMQ 5.5.1，并已开启 `useServerSideResetOffset=true`。ACL 必须允许拓扑、配置、组连接和位点查询，以及目标 Topic 和组上的重置。预览和执行都会查询所选集群的主 Broker；无法确认组离线、路由变化或现有位点变化时拒绝执行。Broker 的离线判断无法阻止客户端或 Proxy 重新连接，请保持客户端停机。

多 Broker 逐队列写入，出错即停止，已写入的队列不会回滚。响应列出已回读验证、拒绝、未验证、回读不一致和未执行的队列。超时后先重新预览检查实际位点。审计日志记录脱敏操作者、环境、组、Topic、操作阶段和各结果计数。

物理消息保留。正常 Topic 位点与重试、死信 Topic 独立，旧的 POP 在途记录和已生成的重试仍可能投递。Broker 会在后续 POP 时应用待处理位点并清理该队列的顺序阻塞状态。位点回读不能验证 FIFO 业务顺序、在途 ACK、重试状态或重启后的持久化。独立的**重试和死信 Topic**面板显示组级重试、死信及指定原 Topic 的 POP 重试路由。消费进度支持展开分队列堆积、拉取位点和最后已消费消息的入库时间。

当前仅支持离线组和普通队列布局，单次最多 256 条可读队列。静态映射、Lite、压缩 Topic、广播客户端本地位点、在线重置、重试或死信清理和刷盘配置写入均未开放。Broker 页面可读查看刷盘策略及相关参数。与 mqadmin 的旧式客户端回退不同，这里使用 5.5.1 的服务端队列重置，并回读实际位点。 [Broker 实现](https://github.com/apache/rocketmq/blob/rocketmq-all-5.5.1/broker/src/main/java/org/apache/rocketmq/broker/processor/AdminBrokerProcessor.java#L2050-L2167) · [mqadmin 实现](https://github.com/apache/rocketmq/blob/rocketmq-all-5.5.1/tools/src/main/java/org/apache/rocketmq/tools/admin/DefaultMQAdminExtImpl.java#L1665-L1685) · [Studio 预览规格](https://apache.googlesource.com/rocketmq-dashboard/+/refs/heads/rocketmq-studio/docs/api-spec.md)

## 远程 MCP

使用 Streamable HTTP，端点为 `POST /mcp/{环境}`。HTTPS 反向代理需保留完整路径和两个 ACL 请求头。每个请求独立认证，带 Origin 的浏览器请求会被拒绝。

在 MCP 客户端的运行环境设置凭据变量。下面的 [Codex 配置](https://developers.openai.com/codex/mcp/) 对应上面的两个环境。

~~~toml
[mcp_servers.rocketmq_test]
url = "https://console.example.com/mcp/test"
env_http_headers = { "X-Access-Key" = "TEST_MQ_USER", "X-Secret-Key" = "TEST_MQ_PASSWORD" }

[mcp_servers.rocketmq_prod]
url = "https://console.example.com/mcp/prod"
env_http_headers = { "X-Access-Key" = "PROD_MQ_USER", "X-Secret-Key" = "PROD_MQ_PASSWORD" }
~~~

通过 `tools/list` 检查权限。权限可组合，省略权限或配置空数组会关闭该环境的 MCP 入口。实际操作仍需 Broker 授权。

| 权限 | 工具 |
| --- | --- |
| `read` | `overview`, `clusters`, `broker` |
| `read` | `topics`, `topic-names`, `topic-route`, `topic` |
| `read` | `groups`, `group`, `producers` |
| `read` | `messages-key`, `messages-id`, `messages-time` |
| `read` | `users`, `acl` |
| `create` | `topic-create`, `group-create` |
| `update` | `topic-update`, `group-update` |
| `delete` | `topic-delete`, `group-delete` |
| `admin` | `user-create`, `user-update`, `user-delete`, `acl-create`, `acl-update` |
| `read` | `group-reset-preview`, `group-retry-topics` |
| `reset` | `group-reset`（还需 `read` 和 `writable = true`，`all` 包含这两项 MCP 权限） |

参数使用字符串，时间使用 RFC 3339 格式。`create` 仅允许创建 Topic 和消费组，需提供主 Broker 地址，并授予账号查询资源是否存在的权限。存在性检查和写入分两次执行，请避免并发创建同名资源。

MCP 重置需要先调用 `group-reset-preview`，传入 `cluster`、`group`、`topic` 和 `mode`（`latest`、`earliest`、`time` 或 `offset`）。`time` 还需 RFC 3339 的 `timestamp`，`offset` 还需 `brokerName`、`queue` 和 `offset`。确认后调用 `group-reset`，传入预览中的 `cluster`、`group`、`topic`、`planId`，以及完整组名 `confirmGroup`。只读环境只提供预览。`create`、`update`、`delete` 和 `admin` 均不包含重置权限。

其他 MCP 写操作直接生效。读取权限可能暴露消息内容和授权详情，请将消息正文视为不可信数据。

HTTP 404 请检查总开关和路径，401 请核对凭据，403 请检查环境权限、ACL 和 Origin，502 请检查 NameServer、Broker 连通性和认证设置。

## 构建与发布

Windows 下使用 PowerShell 7.3+ 执行 `./release.ps1 -BuildOnly`，自动使用 Compose 中的版本。需要 Windows Go 和 WSL 中的 Bash、Docker、Compose 与 curl。脚本完成测试、构建、镜像导出与导入验证，启动临时容器检查登录页和鉴权，随后自动回收。四个部署附件位于 `target/`。单独构建无需发布令牌。

在安装了 Go 和 Docker 的 Linux 或 WSL 环境中，进入项目根目录执行 `bash build.sh`。脚本会运行测试和静态检查，将 Linux amd64 可执行文件输出到 `target/bin/`，将四个发布附件输出到 `target/`。本地调试可运行 `go run ./src -config config.toml`。

维护者可使用 [release.ps1](release.ps1) 发布已提交且工作区干净的版本。需要 PowerShell 7.3+、Git、Go 和 Docker，Windows 使用 WSL 中的 Docker。确认 `origin` 指向 GitHub，`gitee` 指向 Gitee。脚本推送版本标签并上传四个附件，分支改动需单独推送。发布前请检查公开的[配置模板](config.toml)。

以下命令任选其一。参数只填**环境变量名**。默认读取 `GITHUB_TOKEN` 和 `GITEE_TOKEN`，可单独指定任一平台的变量名。只发布一个平台时，请在当前进程中取消另一个平台的默认变量。显式指定的变量必须有值。

~~~powershell
./release.ps1 -v 1.0.1
./release.ps1 -v 1.0.1 -github_token_env MY_GITHUB_TOKEN -gitee_token_env MY_GITEE_TOKEN
~~~

重试时保留 `target/releases/v1.0.1/`，在同一提交上重新执行相同命令。脚本校验缓存文件的摘要并跳过已有的同名附件。

[许可证](LICENSE)
