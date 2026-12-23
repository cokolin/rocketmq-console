# RocketMQ Console

English · [简体中文](README-CN.md)

Manage RocketMQ 5.5 clusters from a web browser or an MCP client. One Go service hosts the web UI and the optional MCP endpoint. It talks to NameServers and Brokers over RocketMQ Remoting.

## Interface language

The sign-in page and console default to English. Use **简体中文** or **English** in the upper right to switch. Switching reloads the page, so finish any edits first. The `rmq_lang` cookie stores only the language for one year in the current browser, including after sign-out. Environment labels, resource names, messages and raw broker data retain their original values. The preference does not change MCP or API responses.

## Deploy on Linux amd64

Download all four assets from [GitHub Releases](https://github.com/cokolin/rocketmq-console/releases) into one directory on the Docker host. Run these commands from that directory. The installer preserves an existing configuration.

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

Open [the console](http://127.0.0.1:18084) on the host. The [Compose file](docker-compose.yml) uses host networking. The default listener accepts loopback connections. For remote use, put an HTTPS reverse proxy in front of it, restrict access and disable logging of credentials and request bodies.

## Connect a cluster

Edit `config.toml` beside `docker-compose.yml` and recreate the container with `sudo docker compose up -d --force-recreate console`. Keep the file readable by UID 10001. The host must reach both the configured NameServers and the Broker addresses they advertise.

1. Enable authentication and authorization on each Broker. Sign in with a RocketMQ ACL 2.0 account for the selected environment.
2. Grant access to primary Broker runtime metrics. The console checks that a signed request succeeds and anonymous access is denied. Check IP exemptions if login fails.
3. Grant only the resource permissions required for the intended operations. Use separate credentials for each environment.

The [default configuration](config.toml) disables MCP and Web writes. The example below enables MCP, gives the test environment full tool access and limits production to reads. Replace the sample hosts. Separate multiple NameServers with commas.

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

The table key selects the environment. `writable` controls Web writes only. Both interfaces enforce Broker ACLs. Web sessions expire after 30 idle minutes or 12 hours by default. Signing out ends the session.

## Web features

- The overview shows cluster or Topic throughput. Broker windows range from 10 seconds to 24 hours. Topic windows are 1 minute, 1 hour, and 24 hours. Longer windows use periodic Broker rollups. The trend chart can display 5, 15, 30, or 60 minutes of samples collected on the current page. The backlog table groups data by Broker, Topic, and consumer group and shows roughly one-minute write and delivery rates. Delivery counters measure deliveries independently of business acknowledgments. The cluster page shows individual Broker settings, dispatch backlog, and failures.
- Inspect Topic routes, create Topics on a primary Broker, change queue counts and permissions, or delete a Topic across a cluster. Select message type, queue type and cleanup policy at creation.
- Inspect producer connections and consumer group subscriptions, offsets and lag. Configure ordering, retries, timeouts and priority. Group deletion can also remove offsets.
- Find messages by Topic and key, ID or queue time range. The UI shows properties and the first 8 KiB of the body. Time scans require a pre-created `rocketmq-console-query` consumer group and read access to the group and Topic. Use the returned offset to page through up to 20 messages at a time.
- Manage ACL users and grants. The account used for the connection and its grants are protected from edits.

## Reset offsets for one topic

1. Stop the consumer group, including gRPC SimpleConsumer clients, and wait for the Brokers to report it offline. In the consumer details below the group list, click a topic in the progress chart to preview a reset. For a group without recorded offsets, use **Select another Topic** to choose from the current cluster.
2. Choose latest, earliest available, or a local timestamp. For an exact offset, select one Broker and queue ID. Preview shows the current, minimum, maximum, and target offsets for each affected queue, with estimated skip and replay counts. Queues with no saved offset show an unknown current position.
3. Check the environment, cluster, group, and topic. Retype the group name and confirm. A preview expires after two minutes and can be used once. Latest uses the queue ends captured at preview time, so messages written later remain available. Wait for readback before restarting consumers.

Execution requires `writable = true`, RocketMQ 5.5.1 primary Brokers with `useServerSideResetOffset=true`, and Broker ACL access to read the relevant topology, configuration, connections, offsets and to reset the selected group and topic. The console checks the selected cluster's primary Brokers before preview and execution. Unknown connectivity, changed queue layout, or changed offsets block execution. Broker connection checks cannot prevent clients or proxies from reconnecting, so keep clients stopped.

The console writes one queue at a time across the selected Brokers and stops on the first failure. It reports verified, denied, unverified, mismatched, and unattempted queues. Previously written queues are retained. After a timeout, obtain a fresh preview and inspect the actual offsets. Audit events record a pseudonymous operator, scope, phase, and outcome counts without credentials or message content.

Messages are retained. Retry and dead-letter topics are independent of the source topic's offset. Old in-flight POP records and existing retries may still be delivered. When the next POP applies a pending reset, Broker clears the affected queue's FIFO block. Offset readback does not establish FIFO processing order, in-flight ACK status, retry state, or persistence across restarts. The consumer detail also shows per-queue lag and the storage timestamp of the last consumed message. The retry and dead-letter panel checks routes for group retry, dead-letter, and the selected source topic's POP retry topics.

This workflow supports offline consumers and conventional queue layouts, with up to 256 readable queues per topic in the selected cluster. Static queue mappings, Lite and compacted topics, broadcast client-local offsets, online resets, retry/DLQ cleanup, and changes to flush settings are outside its scope. Broker details show flush settings as read-only fields. The console uses the server-side queue reset and reads the resulting position back from the Broker. [Broker implementation](https://github.com/apache/rocketmq/blob/rocketmq-all-5.5.1/broker/src/main/java/org/apache/rocketmq/broker/processor/AdminBrokerProcessor.java#L2050-L2167) · [mqadmin implementation](https://github.com/apache/rocketmq/blob/rocketmq-all-5.5.1/tools/src/main/java/org/apache/rocketmq/tools/admin/DefaultMQAdminExtImpl.java#L1665-L1685) · [Studio preview API](https://apache.googlesource.com/rocketmq-dashboard/+/refs/heads/rocketmq-studio/docs/api-spec.md)

## Remote MCP

Use Streamable HTTP at `POST /mcp/{environment}`. Forward the entire path and both ACL headers through the HTTPS proxy. Each request authenticates independently. Browser requests with an Origin header are rejected.

Set the credential variables in the MCP client's environment. These [Codex settings](https://developers.openai.com/codex/mcp/) use the environment names from the example above.

~~~toml
[mcp_servers.rocketmq_test]
url = "https://console.example.com/mcp/test"
env_http_headers = { "X-Access-Key" = "TEST_MQ_USER", "X-Secret-Key" = "TEST_MQ_PASSWORD" }

[mcp_servers.rocketmq_prod]
url = "https://console.example.com/mcp/prod"
env_http_headers = { "X-Access-Key" = "PROD_MQ_USER", "X-Secret-Key" = "PROD_MQ_PASSWORD" }
~~~

Run `tools/list` to check access. Permissions combine. An empty or missing permissions list disables the endpoint for that environment. Broker authorization still applies.

| Permission | Tools |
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
| `reset` | `group-reset` (also requires `read` and `writable = true`. `all` includes both MCP permissions.) |

Tool arguments are strings. Use RFC 3339 timestamps. The `create` permission exposes only Topic and group creation. Provide the primary Broker address and grant the account permission to check for existing resources. Avoid concurrent creation of the same resource. The existence check and write are separate calls.

For a reset, call `group-reset-preview` with `cluster`, `group`, `topic`, and `mode` (`latest`, `earliest`, `time`, or `offset`). Time mode requires an RFC 3339 `timestamp`. Exact-offset mode requires `brokerName`, `queue`, and `offset`. After reviewing the preview, call `group-reset` with the same `cluster`, `group`, `topic`, the returned `planId`, and the exact group name as `confirmGroup`. Read-only environments can preview. Create, update, delete, and admin permissions do not include reset.

Other MCP writes take effect immediately. Read access can expose message contents and ACL details. Treat message bodies as untrusted data.

For HTTP 404 check the global switch and path. For 401 check credentials. For 403 check environment permissions, ACLs and Origin. For 502 check NameServer and Broker connectivity and authentication settings.

## Build and publish

On Windows, run `./release.ps1 -BuildOnly` in PowerShell 7.3+ to use the Compose version. Install Go on Windows and Bash, Docker, Compose and curl in WSL. The script tests, builds, exports and reloads the image, then runs a temporary container to check the login page and authentication. It cleans up the container and leaves four assets in `target/`. Building alone requires no release tokens.

Run `bash build.sh` from the project root on Linux or WSL with Go and Docker installed. The script runs tests and static checks, builds the Linux amd64 binary under `target/bin/` and writes the four release assets to `target/`. For local development run `go run ./src -config config.toml`.

Maintainers can publish a clean commit with [release.ps1](release.ps1) using PowerShell 7.3+, Git, Go and Docker. Windows builds use Docker in WSL. Check that `origin` points to GitHub and `gitee` points to Gitee. The script pushes a version tag and uploads the four assets. Push branch changes separately. Review the public [configuration template](config.toml) before publishing.

Choose one command. Pass **environment variable names** only. The defaults are `GITHUB_TOKEN` and `GITEE_TOKEN`. Each override applies to one platform. Unset the other platform's default variable to skip it. An explicitly named variable must be set in the current process.

~~~powershell
./release.ps1 -v 1.0.1
./release.ps1 -v 1.0.1 -github_token_env MY_GITHUB_TOKEN -gitee_token_env MY_GITEE_TOKEN
~~~

To retry, keep `target/releases/v1.0.1/` and run the same command at the same commit. The script checks cached file hashes and skips existing attachments.

[License](LICENSE)
