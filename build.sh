#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
app=rocketmq-console
version=${2:-1.0.5}
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || exit 2
image="$app:$version"
mkdir -p target/bin
if [[ ${1:-} != --prebuilt ]]; then
    go test ./...
    go vet ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.consoleVersion=$version" -o "target/bin/$app" ./src
fi
test -s "target/bin/$app"

# Only the executable and optional CA bundle enter the image.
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
(cd target && sha256sum "$app-linux-amd64.tar" > SHA256SUMS)
