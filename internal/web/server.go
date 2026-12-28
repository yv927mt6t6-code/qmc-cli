package web

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/flow"
	"qmc-attendance/internal/notify"
	"qmc-attendance/internal/schedule"
)

const defaultAddr = "127.0.0.1:8080"

//go:embed static/index.html
var static embed.FS

type statusState struct {
	LoggedIn        bool                `json:"loggedIn"`
	Detail          string              `json:"detail"`
	Profile         api.UserProfile     `json:"profile"`
	Places          []api.Location      `json:"places"`
	Records         []api.CheckinRecord `json:"records"`
	Summary         api.TodaySummary    `json:"today_summary"`
	Selected        string              `json:"selected"`
	ScheduleHealthy bool                `json:"schedule_healthy"`
	ScheduleDetail  string              `json:"schedule_detail,omitempty"`
	WorkDuration    string              `json:"work_duration,omitempty"`
}

type Server struct {
	mu             sync.Mutex
	cfg            *config.Config
	version        string
	now            func() time.Time
	mux            *http.ServeMux
	client         func(token string) flow.CheckinClient
	stateFor       func(token string) (map[string]any, error)
	sendResult     func(*config.Config, notify.Message) bool
	loginForToken  func(cfg *config.Config) (string, error)
	prepareDetails contacts.DetailFactory
	directory      directoryScope
	monthlyClient  func(cfg *config.Config, token string) flow.MonthlyClient
}

func NewServer(cfg *config.Config, version string) *Server {
	server := &Server{
		cfg:     cfg,
		version: version,
		now:     time.Now,
		mux:     http.NewServeMux(),
		client: func(token string) flow.CheckinClient {
			return api.NewAttendanceClient(cfg.Referer, token, flow.APITimeout)
		},
		stateFor: func(token string) (map[string]any, error) {
			return flow.QueryState(api.NewAttendanceClient(cfg.Referer, token, flow.APITimeout))
		},
		sendResult:     notify.SendResult,
		loginForToken:  auth.LoginForToken,
		prepareDetails: auth.NewContactDetails,
		monthlyClient: func(cfg *config.Config, token string) flow.MonthlyClient {
			return api.NewAttendanceClient(cfg.Referer, token, flow.APITimeout)
		},
	}
	server.mux.HandleFunc("GET /{$}", indexHandler(version))
	server.mux.HandleFunc("GET /api/status", server.handleStatus)
	server.mux.HandleFunc("GET /api/list", server.handleList)
	server.mux.HandleFunc("GET /api/contacts", server.handleContacts)
	server.mux.Handle("POST /api/contacts/phone", http.NewCrossOriginProtection().Handler(http.HandlerFunc(server.handlePhone)))
	server.mux.HandleFunc("POST /api/checkin", server.handleCheckin)
	server.mux.HandleFunc("POST /api/login", server.handleLogin)
	server.mux.HandleFunc("GET /api/configs", server.handleConfigs)
	server.mux.HandleFunc("POST /api/configs", server.handleUpdateConfigs)
	server.mux.HandleFunc("GET /api/schedule", server.handleSchedule)
	server.mux.HandleFunc("POST /api/reapply-preview", server.handleReapplyPreview)
	return server
}

// Serve runs the command entry point and validates its address before binding.
func Serve(cfg *config.Config, version, addr string) int {
	server := NewServer(cfg, version)
	if err := server.ListenAndServe(addr); err != nil {
		fmt.Println(err)
		return 1
	}
	return 0
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/" {
			writer.Header().Set("Cache-Control", "no-store")
			if request.URL.Path == "/api/checkin" {
				if !s.mu.TryLock() {
					writeError(writer, http.StatusConflict, "服务正在处理其他操作，本次未提交")
					return
				}
			} else {
				s.mu.Lock()
			}
			defer s.mu.Unlock()
			if err := s.cfg.Refresh(); err != nil {
				writeError(writer, http.StatusInternalServerError, "重新读取配置失败")
				return
			}
			if request.Context().Err() != nil {
				return
			}
		}
		s.mux.ServeHTTP(writer, request)
	})
}

func (s *Server) ListenAndServe(addr string) error {
	parsed, err := normalizeAddr(addr)
	if err != nil {
		return err
	}
	server := &http.Server{Addr: parsed, Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second}
	fmt.Printf("已监听 http://%s\n按 Ctrl+C 停止\n", parsed)
	return server.ListenAndServe()
}

func normalizeAddr(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		text = defaultAddr
	}
	host, port, err := net.SplitHostPort(text)
	if err != nil {
		return "", fmt.Errorf("监听地址不合法，应写成 <主机>:<端口>（例如 %s）", defaultAddr)
	}
	if host == "" {
		host = "127.0.0.1"
	}
	if strings.ContainsAny(host, "/\\") {
		return "", errors.New("监听地址的主机名不合法")
	}
	if _, err := net.LookupPort("tcp", port); err != nil {
		return "", errors.New("监听地址的端口不合法")
	}
	return net.JoinHostPort(host, port), nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": message})
}

func decodeJSON(r *http.Request, target any) error {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return errors.New("请求体过大或读取失败")
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	if len(strings.TrimSpace(string(data))) == 0 {
		return errors.New("请求体不能为空")
	}
	if r.Header.Get("Content-Type") == "application/x-www-form-urlencoded" {
		values, err := url.ParseQuery(string(data))
		if err != nil {
			return errors.New("表单数据不是合法 URL 编码")
		}
		form, ok := target.(*reapplyPreviewRequest)
		if !ok {
			return errors.New("请求体只能是 JSON")
		}
		for key := range values {
			if key != "month" && key != "reason" {
				return errors.New("网页预检不支持提交参数")
			}
		}
		form.Month, form.Reason = values.Get("month"), values.Get("reason")
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("请求体不是合法 JSON")
	}
	if decoder.More() {
		return errors.New("请求体只能是单个 JSON 对象")
	}
	if hasExtraJSONField(data, target) {
		return errors.New("请求体包含未知字段")
	}
	return nil
}

func hasExtraJSONField(data []byte, target any) bool {
	if request, ok := target.(*reapplyPreviewRequest); ok {
		var shape struct {
			Month  any `json:"month"`
			Reason any `json:"reason"`
		}
		if json.Unmarshal(data, &shape) != nil {
			return true
		}
		var probe map[string]json.RawMessage
		return json.Unmarshal(data, &probe) == nil && (probe["month"] == nil && request.Month == "" && probe["reason"] == nil)
	}
	return false
}

func workDurationSuffix(records []api.CheckinRecord) string {
	var first, last *api.CheckinRecord
	for index := range records {
		record := &records[index]
		if !record.Clocked || record.ClockTime == "" {
			continue
		}
		if first == nil {
			first = record
		}
		last = record
	}
	if first == nil || last == nil || first == last {
		return ""
	}
	start, err := clock.ParseClockTime(first.ClockTime)
	if err != nil {
		return ""
	}
	end, err := clock.ParseClockTime(last.ClockTime)
	if err != nil {
		return ""
	}
	if end < start {
		startDate, startErr := time.Parse(time.DateTime, first.ClockDate)
		endDate, endErr := time.Parse(time.DateTime, last.ClockDate)
		if startErr != nil || endErr != nil || !endDate.After(startDate) {
			return ""
		}
		end += 24 * time.Hour
	}
	minutes := int((end - start) / time.Minute)
	if minutes < 0 {
		return ""
	}
	return fmt.Sprintf("，共计工作时长：%d小时%02d分", minutes/60, minutes%60)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	token, valid, detail := s.ensureToken()
	result := statusState{LoggedIn: valid, Detail: detail}
	result.ScheduleHealthy, result.ScheduleDetail = s.scheduleHealth()
	if !valid {
		writeJSON(w, http.StatusOK, map[string]any{"status": result})
		return
	}
	state, err := s.stateFor(token)
	if err != nil {
		writeError(w, http.StatusBadGateway, "查询考勤状态失败: "+err.Error())
		return
	}
	parsed := api.ParseAttendanceState(state)
	enriched := flow.EnrichStatus(s.cfg, state, flow.LocalOwnDepartment(s.cfg.ContactPath()))
	result.Profile = enriched.Profile
	result.Places = parsed.Locations
	result.Records = api.ParseCheckinRecords(state)
	result.Summary = enriched.Summary
	result.Selected = s.cfg.PlaceName
	result.WorkDuration = workDurationSuffix(result.Records)
	writeJSON(w, http.StatusOK, map[string]any{"status": result})
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	_, state, err := s.todayState()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	parsed := api.ParseAttendanceState(state)
	writeJSON(w, http.StatusOK, map[string]any{
		"profile":   parsed.Profile,
		"locations": parsed.Locations,
		"selected":  s.cfg.PlaceName,
	})
}

func (s *Server) scheduleHealth() (bool, string) {
	inspection := schedule.Inspect(s.cfg)
	if inspection.Error != "" || inspection.BinaryChanged || inspection.Stale {
		return false, inspection.Error
	}
	if inspection.Installed && !inspection.Loaded && inspection.Backend != "crontab" {
		return false, "定时任务未加载"
	}
	return true, ""
}

type checkinRequest struct {
	Place   string `json:"place"`
	Confirm bool   `json:"confirm"`
}

type loginRequest struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

type reapplyPreviewRequest struct {
	Month  string `json:"month"`
	Reason string `json:"reason"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var request loginRequest
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	user := strings.TrimSpace(request.User)
	if user == "" {
		user = strings.TrimSpace(s.cfg.Phone)
	}
	if user == "" || strings.TrimSpace(request.Password) == "" {
		writeError(w, http.StatusBadRequest, "请输入账号和密码")
		return
	}
	candidate := s.cfg.ForLogin(user, request.Password)
	loginToken, loginErr := s.loginForToken(&candidate)
	if loginToken == "" || (loginErr != nil && !auth.ContactSyncFailed(loginToken, loginErr)) {
		writeError(w, http.StatusUnauthorized, "登录失败：账号或密码不对，或服务不可用")
		return
	}
	if err := candidate.SaveLogin(loginToken, false); err != nil {
		writeError(w, http.StatusInternalServerError, "登录成功，但保存 token 失败")
		return
	}
	*s.cfg = candidate
	response := map[string]any{"loggedIn": true, "contactSynced": loginErr == nil}
	if loginErr != nil {
		response["contactSyncError"] = "联系人同步失败，请运行 qmc contacts --refresh"
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleCheckin(w http.ResponseWriter, r *http.Request) {
	var request checkinRequest
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	release, err := flow.BeginCheckin(s.cfg, !request.Confirm)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	defer release()
	token, state, err := s.todayState()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	result, checkErr := flow.Checkin(s.cfg, token, state, flow.CheckinOptions{
		PlaceName:  strings.TrimSpace(request.Place),
		DryRun:     !request.Confirm,
		Now:        s.now(),
		Clock:      s.now,
		Client:     s.client(token),
		SendResult: s.sendResultFor(request.Confirm),
	})
	if checkErr != nil {
		writeError(w, http.StatusUnprocessableEntity, "签到预检失败: "+checkErr.Error())
		return
	}
	response := map[string]any{"result": result, "confirmed": request.Confirm}
	if request.Confirm && result.HasRecord {
		response["review"] = result.Record
	}
	writeJSON(w, http.StatusOK, response)
}

// sendResultFor 只给真实提交注入通知函数；预检返回 nil，flow.Checkin 就不发通知。
func (s *Server) sendResultFor(confirmed bool) func(*config.Config, notify.Message) bool {
	if !confirmed {
		return nil
	}
	return s.sendResult
}

func (s *Server) handleConfigs(w http.ResponseWriter, r *http.Request) {
	items := []map[string]any{}
	for _, spec := range config.AllowedKeys {
		value, exists := s.cfg.FileValue(spec.Key)
		items = append(items, map[string]any{
			"key":         spec.Key,
			"group":       spec.Group,
			"description": spec.Description,
			"secret":      spec.Secret,
			"set":         exists,
			"value":       spec.Mask(value),
			"default":     spec.DefaultText(),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"env_file": s.cfg.EnvFile, "items": items})
}

type updateConfigsRequest struct {
	Items []configUpdate `json:"items"`
}

type configUpdate struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func (s *Server) handleUpdateConfigs(w http.ResponseWriter, r *http.Request) {
	var request updateConfigsRequest
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(request.Items) == 0 {
		writeError(w, http.StatusBadRequest, "至少提供一个配置项")
		return
	}
	updates := map[string]string{}
	fieldErrors := []map[string]string{}
	for _, item := range request.Items {
		key := strings.TrimSpace(item.Key)
		spec, ok := config.FindKey(key)
		if !ok {
			fieldErrors = append(fieldErrors, map[string]string{"key": key, "error": "未知的配置项"})
			continue
		}
		if err := spec.ValidateValue(item.Value); err != nil {
			fieldErrors = append(fieldErrors, map[string]string{"key": spec.Key, "error": err.Error()})
			continue
		}
		updates[spec.Key] = item.Value
	}
	if len(fieldErrors) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"errors": fieldErrors})
		return
	}
	count := len(updates)
	var remove []string
	for key, value := range updates {
		if value == "" {
			remove = append(remove, key)
			delete(updates, key)
		}
	}
	if err := s.cfg.Apply(updates, remove); err != nil {
		writeError(w, http.StatusInternalServerError, "写入 .env 失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": count})
}

type scheduleState struct {
	Backend        string   `json:"backend"`
	Installed      bool     `json:"installed"`
	Loaded         bool     `json:"loaded"`
	Stale          bool     `json:"stale"`
	BinaryChanged  bool     `json:"binary_changed"`
	HasFingerprint bool     `json:"has_fingerprint"`
	Binary         string   `json:"binary"`
	Running        bool     `json:"running"`
	PID            int      `json:"pid"`
	Triggers       []string `json:"triggers"`
	Error          string   `json:"error"`
}

func (s *Server) handleSchedule(w http.ResponseWriter, r *http.Request) {
	inspection := schedule.Inspect(s.cfg)
	result := scheduleState{
		Backend:        inspection.Backend,
		Installed:      inspection.Installed,
		Loaded:         inspection.Loaded,
		Stale:          inspection.Stale,
		BinaryChanged:  inspection.BinaryChanged,
		HasFingerprint: inspection.HasFingerprint,
		Binary:         inspection.Binary,
		Running:        inspection.Running,
		PID:            inspection.PID,
		Triggers:       schedule.InspectionTriggers(inspection),
		Error:          inspection.Error,
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedule": result})
}

func (s *Server) handleReapplyPreview(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.Query()) != 0 {
		writeError(w, http.StatusBadRequest, "网页预检不支持提交参数")
		return
	}
	var request reapplyPreviewRequest
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	reason := strings.TrimSpace(request.Reason)
	if reason == "" {
		reason = config.DefaultMonthlyReapplyReason
	}
	options := flow.MonthlyOptions{
		History: flow.NewMonthlyHistory(s.cfg), Month: strings.TrimSpace(request.Month), Reason: reason,
		DryRun: true, Now: s.now(),
	}
	if err := options.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token := s.cfg.Token
	valid, detail := auth.TokenIsValid(s.cfg, token, false)
	if !valid {
		writeError(w, http.StatusUnauthorized, "未登录："+detail)
		return
	}
	report, err := flow.ReapplyMonth(r.Context(), s.monthlyClient(s.cfg, token), options)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": report})
}

func (s *Server) todayState() (string, map[string]any, error) {
	token, valid, reason := s.ensureToken()
	if !valid {
		return "", nil, fmt.Errorf("未登录：%s", reason)
	}
	state, err := s.stateFor(token)
	if err != nil {
		return "", nil, fmt.Errorf("查询考勤状态失败: %w", err)
	}
	return token, state, nil
}

func (s *Server) ensureToken() (string, bool, string) {
	token := s.cfg.Token
	valid, reason := auth.TokenIsValid(s.cfg, token, false)
	if valid {
		return token, true, reason
	}
	if !auth.HasCredential(s.cfg) {
		return "", false, reason
	}
	newToken, err := s.loginForToken(s.cfg)
	if newToken == "" || (err != nil && !auth.ContactSyncFailed(newToken, err)) {
		return "", false, "续期失败，请重新登录"
	}
	if err := s.cfg.SaveLogin(newToken, false); err != nil {
		return "", false, "保存 token 失败: " + err.Error()
	}
	return newToken, true, "token 已续期"
}

func indexHandler(version string) http.HandlerFunc {
	page, err := static.ReadFile("static/index.html")
	if err != nil {
		return func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "界面资源不可用", http.StatusInternalServerError)
		}
	}
	content := strings.Replace(string(page), "{{.Version}}", version, 1)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-QMC-UI-Version", "v2")
		_, _ = w.Write([]byte(content))
	}
}
