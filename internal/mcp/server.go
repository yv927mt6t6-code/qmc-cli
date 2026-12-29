package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/flow"
	"sync"
)

// 支持的协议版本，从新到旧。
// 2025-11-25 及更早的版本走 initialize 握手，
// 2026-07-28 走每个请求带 _meta 的无状态模式。
var supportedVersions = []string{"2026-07-28", "2025-11-25", "2025-06-18"}

// 协议里这些名字固定：客户端与服务器都靠它对上。
const (
	protocolVersionKey = "io.modelcontextprotocol/protocolVersion"
	serverInfoKey      = "io.modelcontextprotocol/serverInfo"
)

// Server 是一个 MCP 服务。
type Server struct {
	cfg            *config.Config
	name           string
	version        string
	readOnly       bool
	mu             sync.Mutex
	negotiated     string
	stateFor       func(token string) (map[string]any, error)
	loginForToken  func(cfg *config.Config) (string, error)
	prepareDetails contacts.DetailFactory
}

// NewServer 造一个 MCP 服务。cfg 是要用的 .env 配置。
// readOnly 为 true 时只注册并放行只读工具。
func NewServer(cfg *config.Config, name, version string, readOnly bool) *Server {
	return &Server{
		cfg:      cfg,
		name:     name,
		version:  version,
		readOnly: readOnly,
		stateFor: func(token string) (map[string]any, error) {
			return flow.QueryState(context.Background(), api.NewAttendanceClient(cfg.Referer, token, flow.APITimeout))
		},
		loginForToken:  auth.LoginForToken,
		prepareDetails: auth.NewContactDetails,
	}
}

// Serve 在 stdio 上跑服务，直到输入关闭。
func (s *Server) Serve(in io.Reader, out io.Writer) error {
	transport := newTransport(in, out)
	for {
		item, err := transport.read()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		s.handle(transport, item)
	}
}

// handle 处理一条请求或通知。
func (s *Server) handle(transport *transport, item *request) {
	if item.JSONRPC != "" && item.JSONRPC != "2.0" {
		transport.writeError(item.ID, codeInvalidRequest, "只支持 JSON-RPC 2.0")
		return
	}
	version, ok := s.negotiate(item)
	if !ok {
		transport.writeError(item.ID, codeInvalidRequest, "不支持的协议版本")
		return
	}
	// 通知没有 id，不用回响应。
	if item.isNotification() {
		return
	}

	switch item.Method {
	case "initialize":
		s.writeInitialize(transport, item, version)
	case "server/discover":
		s.writeDiscover(transport, item, version)
	case "ping":
		s.writeResult(transport, item, version, map[string]any{})
	case "tools/list":
		s.writeResult(transport, item, version, map[string]any{"tools": toolDefinitions(s.readOnly)})
	case "tools/call":
		s.handleToolCall(transport, item, version)
	default:
		transport.writeError(item.ID, codeMethodNotFound, fmt.Sprintf("不支持的方法：%s", item.Method))
	}
}

// negotiate 定下这次请求用哪个协议版本。
// 老客户端在 initialize 里给版本，新客户端在每个请求的 _meta 里给。
// _meta 放在顶层或 params 里都认，两种客户端都遇到过。
// 协商结果在 s.mu 下读写，响应写入放在锁外。
func (s *Server) negotiate(item *request) (string, bool) {
	version := requestVersion(item)
	if version != "" && !isSupported(version) {
		return "", false
	}
	if item.Method == "initialize" && !item.isNotification() {
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(item.Params, &params) == nil && isSupported(params.ProtocolVersion) {
			version = params.ProtocolVersion
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if version != "" {
		s.negotiated = version
		return version, true
	}
	if s.negotiated != "" {
		return s.negotiated, true
	}
	return latestVersion(), true
}

// requestVersion 从请求里取协议版本：先看顶层 _meta，再看 params._meta。
func requestVersion(item *request) string {
	if item.Meta != nil && item.Meta.ProtocolVersion != "" {
		return item.Meta.ProtocolVersion
	}
	if len(item.Params) == 0 {
		return ""
	}
	var params struct {
		Meta *metaField `json:"_meta"`
	}
	if err := json.Unmarshal(item.Params, &params); err != nil {
		return ""
	}
	if params.Meta == nil {
		return ""
	}
	return params.Meta.ProtocolVersion
}

// isSupported 报告这个协议版本支不支持。
func isSupported(version string) bool {
	for _, item := range supportedVersions {
		if item == version {
			return true
		}
	}
	return false
}

// latestVersion 返回最新的协议版本。
func latestVersion() string {
	return supportedVersions[0]
}

// isModern 报告这个版本是不是无状态的新版协议。
func isModern(version string) bool {
	return version == supportedVersions[0]
}

func (s *Server) instructions() string {
	if s.readOnly {
		return "只读模式：仅用现有 token 查询签到状态、考勤点、考勤历史，不自动续期。通讯录仅查本地数据，不能刷新。"
	}
	return instructions
}

// writeInitialize 回老协议的握手响应。
func (s *Server) writeInitialize(transport *transport, item *request, version string) {
	s.writeResult(transport, item, version, map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": s.name, "version": s.version},
		"instructions":    s.instructions(),
	})
}

// writeDiscover 回新协议的服务发现响应。
func (s *Server) writeDiscover(transport *transport, item *request, version string) {
	s.writeResult(transport, item, version, map[string]any{
		"supportedVersions": supportedVersions,
		"capabilities":      map[string]any{"tools": map[string]any{}},
		"instructions":      s.instructions(),
	})
}

// writeResult 回一条成功响应。
// 新版协议要求结果带 resultType 与 _meta 里的 serverInfo。
func (s *Server) writeResult(transport *transport, item *request, version string, result map[string]any) {
	if isModern(version) {
		result["resultType"] = "complete"
		result["_meta"] = map[string]any{
			serverInfoKey: map[string]any{"name": s.name, "version": s.version},
		}
	}
	if err := transport.write(response{JSONRPC: "2.0", ID: item.ID, Result: result}); err != nil {
		return
	}
}

// handleToolCall 执行一个工具。
func (s *Server) handleToolCall(transport *transport, item *request, version string) {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if len(item.Params) > 0 {
		if err := json.Unmarshal(item.Params, &params); err != nil {
			transport.writeError(item.ID, codeInvalidParams, "参数不是合法的 JSON")
			return
		}
	}
	if params.Name == "" {
		transport.writeError(item.ID, codeInvalidParams, "缺少工具名")
		return
	}
	text, isError := s.callTool(params.Name, params.Arguments)
	result := map[string]any{
		"content": []any{map[string]any{"type": "text", "text": text}},
		"isError": isError,
	}
	s.writeResult(transport, item, version, result)
}
