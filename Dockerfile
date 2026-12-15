FROM golang:1.27.4 AS build
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY src ./src
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /rocketmq-console ./src

FROM scratch
WORKDIR /app
COPY --from=build /rocketmq-console /rocketmq-console
USER 10001:10001
ENTRYPOINT ["/rocketmq-console"]
