package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"time"
)

type command struct {
	Code                    int
	Language                string
	Version                 int
	Opaque                  int
	Flag                    int
	ExtFields               map[string]string
	SerializeTypeCurrentRPC string
}

// Explicit tags preserve the field names of JSON remoting headers.
func (c command) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{"code": c.Code, "language": c.Language, "version": c.Version,
		"opaque": c.Opaque, "flag": c.Flag, "extFields": c.ExtFields,
		"serializeTypeCurrentRPC": c.SerializeTypeCurrentRPC})
}

type reply struct {
	Remark    string
	Code      int
	Opaque    int
	ExtFields map[string]string
	body      []byte
}

type brokerError int

var errCredentials = errors.New("ACL 账号或密码无效，或账号已禁用")

func (code brokerError) Error() string {
	if code == notOnline {
		return "消费组离线"
	}
	if code == 16 {
		return "Broker 拒绝访问，请核对 ACL 权限"
	}
	return fmt.Sprintf("RocketMQ 返回错误码 %d", code)
}

const maxFrame = 32 << 20
const protocolVersion = 513

func invoke(ctx context.Context, env environment, addr string, code int, fields map[string]string, body []byte) (reply, error) {
	header := command{Code: code, Language: "GO", Version: protocolVersion, Opaque: 1,
		SerializeTypeCurrentRPC: "JSON", ExtFields: signedFields(env, fields, body)}
	raw, err := json.Marshal(header)
	if err != nil {
		return reply{}, err
	}
	packet := make([]byte, 8+len(raw)+len(body))
	binary.BigEndian.PutUint32(packet, uint32(len(packet)-4))
	binary.BigEndian.PutUint32(packet[4:], uint32(len(raw)))
	copy(packet[8:], raw)
	copy(packet[8+len(raw):], body)

	dialer := net.Dialer{Timeout: 4 * time.Second}
	connection, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return reply{}, errors.New("无法连接 RocketMQ 节点")
	}
	defer connection.Close()
	stop := context.AfterFunc(ctx, func() { _ = connection.Close() })
	defer stop()
	_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err = connection.Write(packet); err != nil {
		return reply{}, errors.New("RocketMQ 请求发送失败")
	}
	var length uint32
	if err := binary.Read(connection, binary.BigEndian, &length); err != nil || length < 4 || length > maxFrame {
		return reply{}, errors.New("RocketMQ 响应超时或长度无效")
	}
	frame := make([]byte, length)
	if _, err := io.ReadFull(connection, frame); err != nil {
		return reply{}, errors.New("RocketMQ 响应读取失败")
	}
	mark := binary.BigEndian.Uint32(frame)
	size := int(mark & 0xFFFFFF)
	var result reply
	if mark>>24 != 0 || size == 0 || size > len(frame)-4 ||
		json.Unmarshal(frame[4:4+size], &result) != nil || result.Opaque != header.Opaque {
		return reply{}, errors.New("RocketMQ JSON 响应头无效")
	}
	result.body = frame[4+size:]
	if result.Code != 0 {
		if result.Code == 16 && (strings.Contains(result.Remark, "check signature failed") ||
			strings.Contains(result.Remark, "User:"+env.AccessKey+" is disabled") ||
			strings.Contains(result.Remark, "User:"+env.AccessKey+" is not found")) {
			if cancel, ok := ctx.Value(authCancelKey{}).(context.CancelCauseFunc); ok {
				cancel(errCredentials)
			}
			return reply{}, errCredentials
		}
		return result, brokerError(result.Code)
	}
	switch code {
	case 11, 12, 26, 33:
		// Pull, query and view return commit-log records. Broker config is Java properties.
	default:
		if len(result.body) > 0 {
			result.body, err = normalizeJSON(result.body)
			if err != nil {
				return reply{}, err
			}
		}
	}
	return result, nil
}

func signedFields(env environment, fields map[string]string, body []byte) map[string]string {
	result := make(map[string]string, len(fields)+2)
	for key, value := range fields {
		result[key] = value
	}
	if env.AccessKey == "" {
		return result
	}
	result["AccessKey"] = env.AccessKey
	keys := make([]string, 0, len(result))
	for key := range result {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	mac := hmac.New(sha1.New, []byte(env.SecretKey))
	for _, key := range keys {
		_, _ = mac.Write([]byte(result[key]))
	}
	_, _ = mac.Write(body)
	result["Signature"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return result
}

func (env environment) nameserver(ctx context.Context, code int, fields map[string]string) (reply, error) {
	var last error
	for _, addr := range addresses(env.Nameservers) {
		response, err := invoke(ctx, env, addr, code, fields, nil)
		if err == nil {
			return response, nil
		}
		if errors.Is(err, errCredentials) {
			return reply{}, err
		}
		last = err
	}
	if last == nil {
		last = errors.New("未配置 NameServer")
	}
	return reply{}, last
}

func responseJSON(response reply, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	if len(response.body) == 0 {
		return map[string]bool{"ok": true}, nil
	}
	if !json.Valid(response.body) {
		return nil, errors.New("RocketMQ 返回的 JSON 无效")
	}
	return json.RawMessage(response.body), nil
}
