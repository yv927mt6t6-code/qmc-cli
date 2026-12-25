package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"qmc-attendance/internal/geo"
	"strconv"
	"time"
)

// OrgInfo 是量子密信 user-org-info 返回的一条组织信息。
type OrgInfo struct {
	OrgID          string
	OrgName        string
	MainOrg        bool
	DeptID         string
	DeptName       string
	DepartmentID   string
	DepartmentName string
	Position       string
	IsManager      bool
}

// SealClient 是量子密信加密接口（imtwo 的 /mobile/*）的客户端。
// 这套接口必须带国密信封：会话密钥用服务端 SM2 公钥封装，
// 请求体用会话密钥做 SM4 加密，再用会话密钥算 HMAC-SM3 签名。
type SealClient struct {
	http       *HTTPClient
	session    *SealSession
	baseURL    string
	loginID    string
	ticket     string
	appID      string
	orgID      string
	sessionFor func() (*SealSession, error)
}

// NewSealClient 造一个密信接口客户端，ticket 是 CAS 票据。
// orgID 是当前组织 id：App 登录之后的每个请求都带 X-Cas-OrgId 头，
// 还没有组织 id 时留空即可。
func NewSealClient(loginID, ticket, appID, orgID string, timeout time.Duration) (*SealClient, error) {
	return &SealClient{
		http:       NewHTTPClient(timeout),
		sessionFor: NewSealSession,
		baseURL:    SealBase,
		loginID:    loginID,
		ticket:     ticket,
		appID:      appID,
		orgID:      orgID,
	}, nil
}

// FetchOrgInfo 查询当前账号所属的组织列表。
func (c *SealClient) FetchOrgInfo(payload map[string]any) ([]OrgInfo, error) {
	if c.session == nil {
		session, err := c.sessionFor()
		if err != nil {
			return nil, err
		}
		c.session = session
	}
	plain, err := CompactJSON(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化请求体失败: %w", err)
	}
	data, err := c.post(SealOrgInfoPath, plain)
	if err != nil {
		return nil, err
	}
	return parseOrgInfo(data)
}

// MainOrg 从组织列表里取主组织；没有主组织时退回第一条。
func MainOrg(list []OrgInfo) (OrgInfo, bool) {
	if len(list) == 0 {
		return OrgInfo{}, false
	}
	for _, item := range list {
		if item.MainOrg {
			return item, true
		}
	}
	return list[0], true
}

// PostSeal 发一次加密请求：明文进、解密后的 JSON 出。
func (c *SealClient) PostSeal(path, plain string) ([]byte, error) {
	if c.session == nil {
		session, err := c.sessionFor()
		if err != nil {
			return nil, err
		}
		c.session = session
	}
	encrypted, err := c.session.EncryptBody([]byte(plain))
	if err != nil {
		return nil, fmt.Errorf("加密请求体失败: %w", err)
	}
	body := `{"params":"` + encrypted + `"}`
	timestamp := time.Now().UnixMilli()
	headers := map[string]string{
		"Content-Type":      "application/json; charset=utf-8",
		"X-Timestamp":       strconv.FormatInt(timestamp, 10),
		"X-Key-Cipher":      c.session.Cipher(),
		"X-Encrypt-Type":    "1",
		"X-Encrypt-Version": "2",
		"Sign":              SealSign(c.session, timestamp, c.loginID, c.ticket, plain),
		"X-Cas-AppId":       c.appID,
		"X-Cas-LoginId":     c.loginID,
		"X-Cas-Ticket":      c.ticket,
		"X-User-ID":         c.loginID,
		"X-Brand-Model":     "iPhone16_2,27.3",
		"deviceType":        "1",
		"X-Origin":          "ios",
		"app-version":       SealAppVersion,
		"User-Agent":        SealUserAgent,
	}
	if c.orgID != "" {
		headers["X-Cas-OrgId"] = c.orgID
	}
	status, _, data, err := c.http.DoJSON(http.MethodPost, c.baseURL+path, headers, nil, body)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("请求 %s 失败: HTTP %d: %s", path, status, PreviewText(string(data), 200))
	}
	return c.decryptResponse(data)
}

// GetSeal 发一次无参数的加密 GET 请求：响应仍是加密信封。
func (c *SealClient) GetSeal(path string) ([]byte, error) {
	if c.session == nil {
		session, err := c.sessionFor()
		if err != nil {
			return nil, err
		}
		c.session = session
	}
	timestamp := time.Now().UnixMilli()
	headers := map[string]string{
		"X-Timestamp":       strconv.FormatInt(timestamp, 10),
		"X-Key-Cipher":      c.session.Cipher(),
		"X-Encrypt-Type":    "1",
		"X-Encrypt-Version": "2",
		"Sign":              SealSign(c.session, timestamp, c.loginID, c.ticket, ""),
		"X-Cas-AppId":       c.appID,
		"X-Cas-LoginId":     c.loginID,
		"X-Cas-Ticket":      c.ticket,
		"X-User-ID":         c.loginID,
		"X-Brand-Model":     "iPhone16_2,27.3",
		"deviceType":        "1",
		"X-Origin":          "ios",
		"app-version":       SealAppVersion,
		"User-Agent":        SealUserAgent,
	}
	if c.orgID != "" {
		headers["X-Cas-OrgId"] = c.orgID
	}
	status, _, data, err := c.http.DoJSON(http.MethodGet, c.baseURL+path, headers, nil, "")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("请求 %s 失败: HTTP %d: %s", path, status, PreviewText(string(data), 200))
	}
	return c.decryptResponse(data)
}

// decryptResponse 解析 {"data":"<hex>"}：解开会话密钥的 SM4 密文。
func (c *SealClient) decryptResponse(data []byte) ([]byte, error) {
	var body struct {
		Data   string `json:"data"`
		Code   int    `json:"code"`
		Msg    string `json:"msg"`
		RetMsg string `json:"retMsg"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, fmt.Errorf("响应不是 JSON: %s", PreviewText(string(data), 200))
	}
	if body.Data == "" {
		message := body.Msg
		if message == "" {
			message = body.RetMsg
		}
		if message == "" {
			message = "未知错误"
		}
		return nil, fmt.Errorf("服务端返回失败: code %d %s", body.Code, message)
	}
	plain, err := c.session.DecryptBody(body.Data)
	if err != nil {
		return nil, fmt.Errorf("解密响应失败: %w", err)
	}
	return plain, nil
}

// parseOrgInfo 解析组织列表；服务端有时给数组，有时给带 data 的对象。
func parseOrgInfo(plain []byte) ([]OrgInfo, error) {
	var raw []map[string]any
	if err := json.Unmarshal(plain, &raw); err != nil {
		var wrapper struct {
			Data []map[string]any `json:"data"`
		}
		if err := json.Unmarshal(plain, &wrapper); err != nil {
			return nil, fmt.Errorf("组织列表解析失败: %s", PreviewText(string(plain), 200))
		}
		raw = wrapper.Data
	}
	list := make([]OrgInfo, 0, len(raw))
	for _, item := range raw {
		departmentID := geo.StringValue(item["deptId"])
		if departmentID == "" {
			departmentID = geo.StringValue(item["departmentId"])
		}
		departmentName := geo.StringValue(item["deptName"])
		if departmentName == "" {
			departmentName = geo.StringValue(item["departmentName"])
		}
		list = append(list, OrgInfo{
			OrgID:          geo.StringValue(item["orgId"]),
			OrgName:        geo.StringValue(item["orgName"]),
			MainOrg:        boolValue(item["mainOrg"]),
			DeptID:         departmentID,
			DeptName:       departmentName,
			DepartmentID:   departmentID,
			DepartmentName: departmentName,
			Position:       geo.StringValue(item["position"]),
			IsManager:      boolValue(item["isManager"]),
		})
	}
	return list, nil
}

// post 是包内既有加密请求入口。
func (c *SealClient) post(path, plain string) ([]byte, error) {
	return c.PostSeal(path, plain)
}

// boolValue 把 1/0、true/false、"1"/"0" 都认成布尔值。
func boolValue(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case float64:
		return typed != 0
	case string:
		return typed == "1" || typed == "true"
	default:
		return false
	}
}
