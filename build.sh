#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
app=rocketmq-console
version=${2:-1.1.0}
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || exit 2
image="$app:$version"
mkdir -p target/bin
if [[ ${1:-} != --prebuilt ]]; then
    go test ./...
    go vet ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.consoleVersion=$version" -o "target/bin/$app" ./src
fi
test -s "target/bin/$app"

# Only the executable enters the image.
docker build --platform linux/amd64 -t "$image" -f - target/bin <<'EOF'
FROM scratch
WORKDIR /app
COPY --chmod=755 rocketmq-console /rocketmq-console
USER 10001:10001
ENTRYPOINT ["/rocketmq-console"]
EOF
docker save -o "target/$app-linux-amd64.tar" "$image"
sed -E "s|image: rocketmq-console:[^ ]+|image: $image|" docker-compose.yml > target/docker-compose.yml
cp config.toml target/config.example.toml
cd target
sha256sum "$app-linux-amd64.tar" > SHA256SUMS
sha256sum -c SHA256SUMS
docker compose config --quiet
docker load -i "$app-linux-amd64.tar"

# Use an isolated configuration and a random loopback port for the startup check.
cfg=$(mktemp)
cid=''
cleanup() {
    if [[ -n "$cid" ]]; then docker stop "$cid" >/dev/null || true; fi
    rm -f -- "$cfg"
}
trap cleanup EXIT
cat > "$cfg" <<'EOF'
bindAddress = "0.0.0.0"
port = 18084
[envs.smoke]
label = "Smoke"
nameservers = "127.0.0.1:9876"
EOF
chmod 644 "$cfg"
cid=$(docker run --rm -d --publish 127.0.0.1::18084 --mount "type=bind,src=$cfg,dst=/app/config.toml,readonly" "$image")
addr=$(docker port "$cid" 18084/tcp)
curl --noproxy '*' --retry 5 --retry-connrefused --retry-delay 1 --max-time 3 -fsS "http://$addr/login.html" | grep -q RocketMQ
status=$(curl --noproxy '*' --max-time 5 -sS -o /dev/null -w '%{http_code}' "http://$addr/api/environments")
[[ "$status" == 401 ]] || { echo "Expected HTTP 401, got $status" >&2; exit 1; }
echo "$image startup check passed"
