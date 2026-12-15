package main

import (
	"encoding/json"
	"errors"
	"strings"
)

const maxJSONDepth = 100

// FastJSON may emit Java map keys as numbers or objects, which JSON requires to be strings.
func normalizeJSON(body []byte) ([]byte, error) {
	if json.Valid(body) {
		return body, nil
	}
	reader := mapJSON{data: string(body)}
	value, ok := reader.value(0)
	reader.space()
	if !ok || reader.pos != len(reader.data) || !json.Valid([]byte(value)) {
		return nil, errors.New("RocketMQ 返回的 JSON 无效")
	}
	return []byte(value), nil
}

type mapJSON struct {
	data string
	pos  int
}

func (r *mapJSON) space() {
	for r.pos < len(r.data) && strings.ContainsRune(" \r\n\t", rune(r.data[r.pos])) {
		r.pos++
	}
}

func (r *mapJSON) take(char byte) bool {
	r.space()
	if r.pos < len(r.data) && r.data[r.pos] == char {
		r.pos++
		return true
	}
	return false
}

func (r *mapJSON) value(depth int) (string, bool) {
	r.space()
	if depth > maxJSONDepth || r.pos == len(r.data) {
		return "", false
	}
	switch r.data[r.pos] {
	case '{':
		return r.collection(depth, '{', '}')
	case '[':
		return r.collection(depth, '[', ']')
	case '"':
		start := r.pos
		r.pos++
		for r.pos < len(r.data) {
			char := r.data[r.pos]
			r.pos++
			if char == '"' {
				return r.data[start:r.pos], true
			}
			if char == '\\' && r.pos < len(r.data) {
				r.pos++
			}
		}
		return "", false
	default:
		start := r.pos
		for r.pos < len(r.data) && !strings.ContainsRune(" \r\n\t,:]}", rune(r.data[r.pos])) {
			r.pos++
		}
		return r.data[start:r.pos], r.pos > start
	}
}

func (r *mapJSON) collection(depth int, start, end byte) (string, bool) {
	var output strings.Builder
	output.WriteByte(start)
	r.pos++
	if !r.take(end) {
		for {
			part, ok := r.value(depth + 1)
			if !ok {
				return "", false
			}
			if start == '{' {
				if part[0] != '"' {
					part = string(raw(part))
				}
				output.WriteString(part)
				output.WriteByte(':')
				if !r.take(':') {
					return "", false
				}
				part, ok = r.value(depth + 1)
				if !ok {
					return "", false
				}
			}
			output.WriteString(part)
			if r.take(end) {
				break
			}
			if !r.take(',') {
				return "", false
			}
			output.WriteByte(',')
		}
	}
	output.WriteByte(end)
	return output.String(), true
}
