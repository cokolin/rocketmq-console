# RocketMQ Console

English · [简体中文](README-CN.md)

Manage RocketMQ 5.5 clusters from a web browser or an MCP client. One Go service hosts the web UI and the optional MCP endpoint. It talks to NameServers and Brokers over RocketMQ Remoting.

## Deploy on Linux amd64

Download all four assets from [GitHub Releases](https://github.com/cokolin/rocketmq-console/releases) into one directory on the Docker host. Run these commands from that directory. The installer preserves an existing configuration.

~~~bash
sudo install -d -m 0750 /data/rocketmq/console
sha256sum -c SHA256SUMS
sudo docker load -i rocketmq-console-linux-amd64.tar
if ! sudo test -e /data/rocketmq/console/config.toml; then
  sudo install -m 0600 -o 10001 -g 10001 config.example.toml /data/rocketmq/console/config.toml
fi
sudo -e /data/rocketmq/console/config.toml
sudo docker compose config --quiet
sudo docker compose up -d --force-recreate console
sudo docker compose logs --tail 30 console
~~~

Open [the console](http://127.0.0.1:18084) on the host. The [Compose file](docker-compose.yml) uses host networking. The default listener accepts loopback connections. For remote use, put an HTTPS reverse proxy in front of it, restrict access and disable logging of credentials and request bodies.

## Connect a cluster

Edit `/data/rocketmq/console/config.toml` and recreate the container with `sudo docker compose up -d --force-recreate console`. Keep the file readable by UID 10001. The host must reach both the configured NameServers and the Broker addresses they advertise.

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

- Review cluster topology, Broker settings, throughput, dispatch backlog and failures. Delivery counters measure deliveries independently of business acknowledgments. The page keeps up to 120 samples over 30 minutes.
- Inspect Topic routes, create Topics on a primary Broker, change queue counts and permissions, or delete a Topic across a cluster. Select message type, queue type and cleanup policy at creation.
- Inspect producer connections and consumer group subscriptions, offsets and lag. Configure ordering, retries, timeouts and priority. Group deletion can also remove offsets.
- Find messages by Topic and key, ID or queue time range. The UI shows properties and the first 8 KiB of the body. Time scans require a pre-created `rocketmq-console-query` consumer group and read access to the group and Topic. Use the returned offset to page through up to 20 messages at a time.
- Manage ACL users and grants. The account used for the connection and its grants are protected from edits.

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

Run `tools/list` to check access. Permissions combine. An empty or missing permissions list disables the endpoint for that environment. `all` exposes all 25 tools. Broker authorization still applies.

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

Tool arguments are strings. Use RFC 3339 timestamps. The `create` permission exposes only Topic and group creation. Provide the primary Broker address and grant the account permission to check for existing resources. Avoid concurrent creation of the same resource. The existence check and write are separate calls.

**MCP writes take effect without a Web confirmation dialog.** Read access can expose message contents and ACL details. Treat message bodies as untrusted data.

For HTTP 404 check the global switch and path. For 401 check credentials. For 403 check environment permissions, ACLs and Origin. For 502 check NameServer and Broker connectivity and authentication settings.

## Build and publish

Run `bash build.sh` from the project root on Linux or WSL with Go and Docker installed. The script runs tests and static checks, builds the Linux amd64 binary under `target/bin/` and writes the four release assets to `target/`. For local development run `go run ./src -config config.toml`.

Maintainers can publish a clean commit with [release.ps1](release.ps1) using PowerShell 7.3+, Git, Go and Docker. Windows builds use Docker in WSL. Check that `origin` points to GitHub and `gitee` points to Gitee. The script pushes a version tag and uploads the four assets. Push branch changes separately. Review the public [configuration template](config.toml) before publishing.

Choose one command. Pass **environment variable names** only. The defaults are `GITHUB_TOKEN` and `GITEE_TOKEN`. Each override applies to one platform. Unset the other platform's default variable to skip it. An explicitly named variable must be set in the current process.

~~~powershell
./release.ps1 -v 1.0.1
./release.ps1 -v 1.0.1 -github_token_env MY_GITHUB_TOKEN -gitee_token_env MY_GITEE_TOKEN
~~~

To retry, keep `target/releases/v1.0.1/` and run the same command at the same commit. The script checks cached file hashes and skips existing attachments.

[License](LICENSE)
