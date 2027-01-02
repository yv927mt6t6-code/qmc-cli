package api

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	ReapplyFormModelPath = "/iwork-oa-platform/formModel/v2/getForm"
	ReapplyPreviewPath   = "/iwork-oa-platform/formData/preview"
	ReapplySubmitPath    = "/iwork-oa-platform/formData/submit"
	ReapplyFormPage      = "https://imzyy.zdxlz.com/oa-web-app/ApplymobileForm"
	ReapplyFormCode      = "bukashenqing"
)

// OA 平台（iwork-oa-platform）里本工具允许调用的只读接口。
// 路径常量集中在这里，与考勤那套放在一起。
const (
	// OAPlatformCountPath 是「待我审批」的数量。
	OAPlatformCountPath = "/iwork-oa-platform/oa/v2/countNeedToExecuteNum"
	// OAPlatformTaskListPath 是待我审批的列表（queryType=penDing）。
	OAPlatformTaskListPath = "/iwork-oa-platform/oa/v2/taskNeedToExecute"
	// OAPlatformProcInstListPath 是「我发起的 / 已审批 / 我收到」的列表。
	OAPlatformProcInstListPath = "/iwork-oa-platform/oa/v2/procInstList"
	// OAPlatformFormDataPath 是单据详情（表单数据）。
	OAPlatformFormDataPath = "/iwork-oa-platform/formData/queryOne"
	// OAPlatformActionRecordsPath 是审批流转记录。
	OAPlatformActionRecordsPath = "/iwork-oa-platform/proc/queryActionRecords"
)

// OA 子应用（oa-web-app）的授权参数。
// OA 与考勤共用同一个网关与同一套加密，但凭据是分开的两套：
// seal 的 client_id、redirect_uri、oauth 的 client_id 与 clientAppName 都不同，
// 混用会被网关拒（两枚 token 的 client_id、appId 与有效期都不一样）。
// 这些值来自公开的客户端内置参数，不是密钥。
const (
	OAClientID      = "oabg_app"
	OAClientAppName = "oa"
	OASealClientID  = "778e517d0084424eb3744646350d1c44"
	OARedirectURI   = "https://imzyy.zdxlz.com/oa-web-app/workMobile"
	// OAReferer 是 OA 业务请求的 Referer（OA H5 的入口页）。
	OAReferer = OARedirectURI
)

const (
	OAAPIBase           = "https://imzyy.zdxlz.com/oa-api"
	OAuthTokenPath      = "/iwork-client-server/oauth/oauth/token"
	ClockSubmitPath     = "/iwork-attendance/att/app/clock/submit"
	ClockQueryPath      = "/iwork-attendance/att/app/clock/query"
	MatchNodePath       = "/iwork-attendance/att/app/getMatchNode"
	GetUserPath         = "/iwork-attendance/att/app/get/user"
	CensusMonthUserPath = "/iwork-attendance/att/census/month/user"
	CensusMonthEvPath   = "/iwork-attendance/att/census/month/ev"
	// 以下三个是考勤侧的只读查询接口：补卡次数上限、当日已提交申请、打卡提醒配置。
	// 路径来自考勤 H5 的前端源码，与签到那套同属 /oa-api/iwork-attendance 网关，
	// 用同一枚考勤 token、同一套加密通道，不引入新凭据。
	ReapplyLimitsPath  = "/iwork-attendance/att/app/getLimitAndRecheckTimes"
	ProcessListPath    = "/iwork-attendance/att/app/getProcessList"
	ReminderConfigPath = "/iwork-attendance/att/v1.1/reminderConfig/getUserConfigInfo"
	RSAPublicKey       = "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEA6vw+Ro7e4YYXUHnrC/RXYQTLAXK5pzBG" +
		"9lsqb1+aiil9u8zSuYEMssGqM3WdPQAoPvLOME1kf0w0I2p2wrVKIq0M1Qu4zAWjHFgk4bjckIfs" +
		"SzdUkzQGnMWzU9EbQdyHky6hxGWfVxjY2o8QLQLbmmjRrgfrGRs8/rsa1PFytkp1+LauiNObSaiH" +
		"bC1FVoi6t2C7vKuEtNA2zkOuZ5642sltCUwfzjCGiV16b0OQ0MmQZdo+SSlfE77PS9AJD4dOQ7AX" +
		"gwy23BvLraYmpn1vwCB9NogZMUnjUO3PwFtOC3N99CjrR/B5qkJORy8a2rvtG/X1N3RmL6qh9b4k" +
		"T69sMwIDAQAB"
	SignSalt                = "B2BEAD97E8DB16A5D80A309C768606F3"
	AESIV                   = "0102030405060708"
	AESKeyLength            = 16
	UserAgent               = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) zdxlz-app/3.18.0"
	OAuthClientID           = "kqdk_app"
	OAuthClientSecret       = "secret"
	OAuthGrantType          = "iwork_token"
	OAuthClientAppName      = "att"
	OAuthOrigin             = "IOS"
	SealBase                = "https://imtwo.zdxlz.com"
	SealAuthorizePath       = "/seal/oauth2/authorize"
	SealLoginPath           = "/seal/login"
	SealExchangeCodePath    = "/seal/exchange-code"
	SealNativeAuthorizePath = "/seal/oauth2/native_authorize"
	SealNativeResponseType  = "code"
	AttendanceClientID      = "ce79fa31573d4839befc00a1ae4e0a18"
	AttendanceRedirectURI   = "https://imzyy.zdxlz.com/oa-att-app/iworkClock"
	AttendanceScope         = "openid profile phone email offline_access address"
	AttendanceState         = "445320"
	AttendanceAppID         = "6610040000"
	ExchangeCodeVersion     = "1.0"
)

const (
	// SealOrgInfoPath 是量子密信「我所属的组织」接口：组织 id 从这里取。
	SealOrgInfoPath = "/mobile/api/address-book/v3/user-org-info"
	// SealSM2PubKeyX / SealSM2PubKeyY 是服务端 SM2 公钥的仿射坐标。
	// 客户端用它把本次请求的会话密钥封装起来，服务端才解得开。
	SealSM2PubKeyX = "428a231a232afa11d676f2567b3b87b89b963bb56142bbb8ff5c201af488b476"
	SealSM2PubKeyY = "3a874e573703b523e7b0f447e7acbbe4bda48b1b104d4a2dea734709b73d5dac"
	// SealAppVersion / SealUserAgent 是密信 App 的客户端标识。
	SealAppVersion = "3.16.0"
	SealUserAgent  = "CTQIMApplication/20 CFNetwork/3896.300.71.1.4 Darwin/27.3.0"
)

// ShiftOnDuty / ShiftOffDuty 是服务端场次代码：1 = 上班卡，2 = 下班卡。
const (
	ShiftOnDuty  = 1
	ShiftOffDuty = 2
)

// webReferer 拼出签到请求的 Referer。
func webReferer(code, state string) string {
	return fmt.Sprintf("https://imzyy.zdxlz.com/oa-att-app/iworkClock?code=%s&state=%s", code, state)
}

func encodeURI(text string) string {
	const safe = "!~*'()"
	const hexDigits = "0123456789ABCDEF"
	var out strings.Builder
	for _, char := range []byte(text) {
		if (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') ||
			strings.IndexByte(safe, char) >= 0 || char == '-' || char == '_' || char == '.' {
			out.WriteByte(char)
			continue
		}
		out.WriteByte('%')
		out.WriteByte(hexDigits[char>>4])
		out.WriteByte(hexDigits[char&0x0f])
	}
	return out.String()
}

func CompactJSON(value any) (string, error) {
	if value == nil {
		return "null", nil
	}
	buffer := &bytes.Buffer{}
	encoder := json.NewEncoder(buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", fmt.Errorf("序列化 JSON 失败: %w", err)
	}
	return strings.TrimRight(buffer.String(), "\n"), nil
}

func generateAESKey() (string, error) {
	// 服务端只要求 16 个大写字母，不必按字母表逐个随机取：
	// 直接读随机字节再映射到 A-Z，一次系统调用就够了。
	raw := make([]byte, AESKeyLength)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	letters := "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for index, value := range raw {
		raw[index] = letters[value%byte(len(letters))]
	}
	return string(raw), nil
}

func PKCS7Pad(data []byte, blockSize int) []byte {
	padding := blockSize - len(data)%blockSize
	result := make([]byte, 0, len(data)+padding)
	result = append(result, data...)
	return append(result, bytes.Repeat([]byte{byte(padding)}, padding)...)
}

func pkcs7Unpad(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("解密结果为空")
	}
	padding := int(data[len(data)-1])
	if padding <= 0 || padding > len(data) || padding > aes.BlockSize {
		return nil, fmt.Errorf("填充长度非法")
	}
	for _, value := range data[len(data)-padding:] {
		if int(value) != padding {
			return nil, fmt.Errorf("填充内容非法")
		}
	}
	return data[:len(data)-padding], nil
}

func encryptBody(payload any, aesKey string) (string, error) {
	raw, err := CompactJSON(payload)
	if err != nil {
		return "", err
	}
	encoded := encodeURI(base64.StdEncoding.EncodeToString([]byte(raw)))
	block, err := aes.NewCipher([]byte(aesKey))
	if err != nil {
		return "", err
	}
	plain := PKCS7Pad([]byte(encoded), aes.BlockSize)
	cipherText := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, []byte(AESIV)).CryptBlocks(cipherText, plain)
	return base64.StdEncoding.EncodeToString(cipherText), nil
}

// encryptEnvelope 组装一次「AES 加密 + X-Sign 签名」的请求信封。
// 考勤与 OA 两个子应用共用它：网关与加密方式一样，只是 token 与 Referer 不同。
// 返回会话密钥、请求体与请求头。
func encryptEnvelope(payload any, referer, token string) (string, string, map[string]string, error) {
	aesKey, err := newAESKey()
	if err != nil {
		return "", "", nil, fmt.Errorf("生成会话密钥失败: %w", err)
	}
	bodyData, err := encryptBody(payload, aesKey)
	if err != nil {
		return "", "", nil, fmt.Errorf("加密请求体失败: %w", err)
	}
	rawBody, err := CompactJSON(map[string]string{"bodyData": bodyData})
	if err != nil {
		return "", "", nil, fmt.Errorf("序列化请求体失败: %w", err)
	}
	timestamp := time.Now().UnixMilli()
	sign, err := computeSign(timestamp, bodyData)
	if err != nil {
		return "", "", nil, fmt.Errorf("计算签名失败: %w", err)
	}
	encryptedKey, err := rsaEncrypt(aesKey)
	if err != nil {
		return "", "", nil, fmt.Errorf("加密会话密钥失败: %w", err)
	}
	headers := map[string]string{
		"X-Encrypt-AES-Key": encryptedKey,
		"X-Sign":            sign,
		"X-TIMESTAMP":       strconv.FormatInt(timestamp, 10),
		"Content-Type":      "application/json;charset=utf-8",
		"Accept":            "application/json, text/plain, */*",
		"tenant-id":         "0",
		"Origin":            "https://imzyy.zdxlz.com",
		"Referer":           referer,
		"User-Agent":        UserAgent,
	}
	if token != "" {
		headers["Authorization"] = token
	}
	return aesKey, rawBody, headers, nil
}

// decryptBodyRaw 解密响应并还原出原始 JSON 字节。
func decryptBodyRaw(body, aesKey string) ([]byte, error) {
	cipherText, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return nil, fmt.Errorf("密文不是合法 base64: %w", err)
	}
	block, err := aes.NewCipher([]byte(aesKey))
	if err != nil {
		return nil, fmt.Errorf("AES 密钥非法: %w", err)
	}
	if len(cipherText) == 0 || len(cipherText)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("密文长度不是 AES 分组倍数")
	}
	plain := make([]byte, len(cipherText))
	cipher.NewCBCDecrypter(block, []byte(AESIV)).CryptBlocks(plain, cipherText)
	plain, err = pkcs7Unpad(plain)
	if err != nil {
		return nil, err
	}
	decoded, err := url.QueryUnescape(string(plain))
	if err != nil {
		return nil, fmt.Errorf("URL 解码失败: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(decoded)
	if err != nil {
		return nil, fmt.Errorf("响应不是合法 base64: %w", err)
	}
	return raw, nil
}

func decryptBody(body, aesKey string) (map[string]any, error) {
	raw, err := decryptBodyRaw(body, aesKey)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("响应不是合法 JSON: %w", err)
	}
	return result, nil
}

// decryptBodyNumbers 与 decryptBody 一样，但把 JSON 里的数字保留成 json.Number。
// 表单实例 id、流程实例 id 这类 19 位大整数用 float64 存会丢精度，
// 转成字符串时就已经不是原来那个 id 了。
func decryptBodyNumbers(body, aesKey string) (map[string]any, error) {
	if strings.HasPrefix(body, `"`) {
		if err := json.Unmarshal([]byte(body), &body); err != nil {
			return nil, err
		}
	}
	raw, err := decryptBodyRaw(body, aesKey)
	if err != nil {
		return nil, err
	}
	if !json.Valid(raw) {
		return nil, ErrOAResponse
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var result map[string]any
	if err := decoder.Decode(&result); err != nil {
		return nil, fmt.Errorf("响应不是合法 JSON: %w", err)
	}
	return result, nil
}

func rsaEncrypt(plaintext string) (string, error) {
	der, err := base64.StdEncoding.DecodeString(RSAPublicKey)
	if err != nil {
		return "", fmt.Errorf("内置 RSA 公钥不是合法 base64: %w", err)
	}
	key, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return "", fmt.Errorf("解析 RSA 公钥失败: %w", err)
	}
	rsaKey, ok := key.(*rsa.PublicKey)
	if !ok {
		return "", fmt.Errorf("内置公钥不是 RSA 公钥")
	}
	//lint:ignore SA1019 服务端协议要求 RSA PKCS#1 v1.5 填充，单改客户端会导致密文无法解密。
	encrypted, err := rsa.EncryptPKCS1v15(rand.Reader, rsaKey, []byte(plaintext))
	if err != nil {
		return "", fmt.Errorf("RSA 加密失败: %w", err)
	}
	return base64.StdEncoding.EncodeToString(encrypted), nil
}

func computeSign(timestamp int64, bodyData string) (string, error) {
	payload, err := CompactJSON(map[string]string{"bodyData": bodyData})
	if err != nil {
		return "", err
	}
	raw := SignSalt + strconv.FormatInt(timestamp, 10) + payload
	sum := md5.Sum([]byte(raw))
	return hex.EncodeToString(sum[:]), nil
}
