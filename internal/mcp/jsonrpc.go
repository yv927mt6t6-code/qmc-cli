package mcp

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
)

// JSON-RPC 2.0 的错误码，协议规定的那几个。
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

// request 是一条 JSON-RPC 请求或通知。
// id 用 json.RawMessage 存：JSON-RPC 的 id 可以是数字、字符串或 null，
// 原样回传才不会让客户端对不上。
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	Meta    *metaField      `json:"_meta,omitempty"`
}

// response 是一条 JSON-RPC 响应。
type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcError 是 JSON-RPC 的错误对象。
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// metaField 是请求里的 _meta 字段。
// 新版协议把协议版本与客户端信息放在这里。
type metaField struct {
	ProtocolVersion string `json:"io.modelcontextprotocol/protocolVersion,omitempty"`
	ClientInfo      *struct {
		Name    string `json:"name,omitempty"`
		Version string `json:"version,omitempty"`
	} `json:"io.modelcontextprotocol/clientInfo,omitempty"`
}

// isNotification 报告这条消息是不是通知（没有 id，收到后不用回）。
func (r *request) isNotification() bool {
	trimmed := string(r.ID)
	return trimmed == "" || trimmed == "null"
}

// transport 是 stdio 传输：一行一条 JSON 消息。
type transport struct {
	reader *bufio.Reader
	writer io.Writer
}

// newTransport 造一个 stdio 传输。
func newTransport(reader io.Reader, writer io.Writer) *transport {
	return &transport{reader: bufio.NewReader(reader), writer: writer}
}

// read 读一条请求。
// 遇到空行就跳过；遇到解析不了的 JSON 就回一条错误响应再继续读。
// 返回 io.EOF 表示客户端关掉了输入。
func (t *transport) read() (*request, error) {
	for {
		line, err := t.reader.ReadString('\n')
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			item := &request{}
			if decodeErr := json.Unmarshal([]byte(trimmed), item); decodeErr != nil {
				t.writeError(nil, codeParseError, "解析不了这条 JSON 消息")
				if err != nil {
					return nil, err
				}
				continue
			}
			return item, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// write 写一条响应。
func (t *transport) write(item response) error {
	data, err := json.Marshal(item)
	if err != nil {
		return err
	}
	_, err = t.writer.Write(append(data, '\n'))
	return err
}

// writeError 写一条错误响应。
func (t *transport) writeError(id json.RawMessage, code int, message string) {
	_ = t.write(response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}})
}
