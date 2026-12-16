#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
app=rocketmq-console
image="$app:1.0.0"
mkdir -p target/bin
if [[ ${1:-} != --prebuilt ]]; then
    go test ./...
    go vet ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "target/bin/$app" ./src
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
cp docker-compose.yml target/
cp config.toml target/config.example.toml
(cd target && sha256sum "$app-linux-amd64.tar" > SHA256SUMS)
