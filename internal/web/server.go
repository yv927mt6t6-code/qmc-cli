package web

import (
	"bytes"
	"context"
	"crypto/rand"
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
	"sync/atomic"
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

type checkinPreview struct {
	id      string
	version [32]byte
	issued  time.Time
}
type Server struct {
	preview checkinPreview // checkinMu 保护单次确认
	// mu 串行化配置更新和快照发布。每个请求用同一份只读快照访问外部服务。
	mu             sync.Mutex
	cfg            atomic.Pointer[config.Config]
	checkinMu      sync.Mutex
	renewing       chan struct{}
	version        string
	now            func() time.Time
	mux            *http.ServeMux
	client         func(*config.Config) flow.CheckinClient
	stateFor       func(context.Context, *config.Config) (map[string]any, error)
	sendResult     func(*config.Config, notify.Message) notify.Outcome
	loginForToken  func(context.Context, *config.Config) (string, string, error)
	prepareDetails func(context.Context, *config.Config) (contacts.FetchUserDetailFunc, error)
	directory      directoryScope
	monthlyClient  func(cfg *config.Config, token string) flow.MonthlyClient
}

func NewServer(cfg *config.Config, version string) *Server {
	server := &Server{
		version:  version,
		renewing: make(chan struct{}, 1),
		now:      time.Now,
		mux:      http.NewServeMux(),
		client: func(cfg *config.Config) flow.CheckinClient {
			return api.NewAttendanceClient(cfg.Referer, cfg.Token, flow.APITimeout)
		},
		loginForToken:  auth.LoginForTokenAndTicketContext,
		prepareDetails: auth.NewContactDetailsContext,
		monthlyClient: func(cfg *config.Config, token string) flow.MonthlyClient {
			return api.NewAttendanceClient(cfg.Referer, token, flow.APITimeout)
		},
	}
	server.cfg.Store(cfg.Clone())
	server.stateFor = func(ctx context.Context, cfg *config.Config) (map[string]any, error) {
		return flow.QueryState(ctx, server.client(cfg))
	}
	server.mux.HandleFunc("GET /{$}", indexHandler(version))
	server.mux.HandleFunc("GET /api/status", server.handleStatus)
	server.mux.HandleFunc("GET /api/list", server.handleList)
	server.mux.HandleFunc("GET /api/contacts", server.handleContacts)
	server.mux.HandleFunc("POST /api/contacts/phone", server.handlePhone)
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

// refreshConfig 与 SaveLogin、Apply 共用写锁，防止旧快照覆盖后续更新。
func (s *Server) refreshConfig() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg.Load().Clone()
	if err := next.Refresh(); err != nil {
		return err
	}
	s.cfg.Store(next)
	return nil
}

func (s *Server) saveLogin(candidate *config.Config, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := candidate.SaveLogin(token, false); err != nil {
		return err
	}
	s.cfg.Store(candidate)
	return nil
}

const maxRequestBody = 1 << 20

func (s *Server) Handler() http.Handler {
	protection := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/" {
			writer.Header().Set("Cache-Control", "no-store")
			if err := protection.Check(request); err != nil {
				writeError(writer, http.StatusForbidden, "不允许跨站请求")
				return
			}
			if request.Method == http.MethodPost {
				request.Body = http.MaxBytesReader(writer, request.Body, maxRequestBody)
			}
			if request.URL.Path == "/api/checkin" {
				if !s.checkinMu.TryLock() {
					writeError(writer, http.StatusConflict, "服务正在处理其他操作，本次未提交")
					return
				}
				defer s.checkinMu.Unlock()
			}
			if err := s.refreshConfig(); err != nil {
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

func readJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			writeError(w, http.StatusRequestEntityTooLarge, "请求体过大")
		} else {
			writeError(w, http.StatusBadRequest, "请求体读取失败")
		}
		return false
	}
	if err := decodeJSON(data, r.Header.Get("Content-Type"), target); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

func decodeJSON(data []byte, contentType string, target any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("请求体不能为空")
	}
	if contentType == "application/x-www-form-urlencoded" {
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
	cfg, valid, detail := s.ensureToken(r.Context(), s.cfg.Load())
	result := statusState{LoggedIn: valid, Detail: detail}
	result.ScheduleHealthy, result.ScheduleDetail = scheduleHealth(cfg)
	if !valid {
		writeJSON(w, http.StatusOK, map[string]any{"status": result})
		return
	}
	state, err := s.stateFor(r.Context(), cfg)
	if err != nil {
		writeError(w, http.StatusBadGateway, "查询考勤状态失败: "+err.Error())
		return
	}
	parsed := api.ParseAttendanceState(state)
	enriched := flow.EnrichStatus(cfg, state, flow.LocalOwnDepartment(cfg))
	result.Profile = enriched.Profile
	result.Places = parsed.Locations
	result.Records = api.ParseCheckinRecords(state)
	result.Summary = enriched.Summary
	result.Selected = cfg.PlaceName
	result.WorkDuration = workDurationSuffix(result.Records)
	writeJSON(w, http.StatusOK, map[string]any{"status": result})
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	cfg, state, err := s.todayState(r.Context(), s.cfg.Load())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	parsed := api.ParseAttendanceState(state)
	writeJSON(w, http.StatusOK, map[string]any{
		"profile":   parsed.Profile,
		"locations": parsed.Locations,
		"selected":  cfg.PlaceName,
	})
}

func scheduleHealth(cfg *config.Config) (bool, string) {
	inspection := schedule.Inspect(cfg)
	return inspection.Error == "", inspection.Error
}

type checkinRequest struct {
	PreviewID string `json:"previewId"`
	Place     string `json:"place"`
	Confirm   bool   `json:"confirm"`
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
	if !readJSON(w, r, &request) {
		return
	}
	current := s.cfg.Load()
	user := strings.TrimSpace(request.User)
	if user == "" {
		user = strings.TrimSpace(current.Phone)
	}
	if user == "" || strings.TrimSpace(request.Password) == "" {
		writeError(w, http.StatusBadRequest, "请输入账号和密码")
		return
	}
	candidate := current.ForLogin(user, request.Password)
	_, loginToken, loginErr := s.loginForToken(r.Context(), &candidate)
	if r.Context().Err() != nil {
		return
	}
	if loginToken == "" || (loginErr != nil && !auth.ContactSyncFailed(loginToken, loginErr)) {
		writeError(w, http.StatusUnauthorized, "登录失败：账号或密码不对，或服务不可用")
		return
	}
	if err := s.saveLogin(&candidate, loginToken); err != nil {
		writeError(w, http.StatusInternalServerError, "登录成功，但保存 token 失败")
		return
	}
	response := map[string]any{"loggedIn": true, "contactSynced": loginErr == nil}
	if loginErr != nil {
		response["contactSyncError"] = "联系人同步失败，请运行 qmc contacts --refresh"
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleCheckin(w http.ResponseWriter, r *http.Request) {
	var request checkinRequest
	if !readJSON(w, r, &request) {
		return
	}
	cfg := s.cfg.Load()
	// Handler 已对整个 /api/checkin 请求持有 checkinMu，竞争请求在入口即 409，
	// 这里在锁内取走并清空预检标记，保证并发双 confirm 只有一个能匹配提交。
	preview := s.preview
	s.preview = checkinPreview{}
	if request.Confirm && (preview.id == "" || preview.id != request.PreviewID) {
		writeError(w, http.StatusConflict, "请重新预检后确认")
		return
	}
	release, err := flow.BeginCheckin(cfg, !request.Confirm)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	defer release()
	cfg, state, err := s.todayState(r.Context(), cfg)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	now := s.now()
	version := flow.CheckinVersion(cfg, state, now, strings.TrimSpace(request.Place))
	if request.Confirm && (now.Before(preview.issued) || now.Sub(preview.issued) >= 2*time.Minute || version != preview.version) {
		writeError(w, http.StatusConflict, "预检已过期或签到信息已变化，请重新预检")
		return
	}
	result, checkErr := flow.Checkin(r.Context(), cfg, cfg.Token, state, flow.CheckinOptions{
		PlaceName:  strings.TrimSpace(request.Place),
		DryRun:     !request.Confirm,
		Now:        now,
		Clock:      s.now,
		Client:     s.client(cfg),
		SendResult: s.sendResult,
	})
	if errors.Is(checkErr, flow.ErrUnconfirmed) {
		writeError(w, http.StatusBadGateway, flow.ErrUnconfirmed.Error())
		return
	}
	if checkErr != nil {
		writeError(w, http.StatusUnprocessableEntity, "签到预检失败: "+checkErr.Error())
		return
	}
	response := map[string]any{"result": result, "confirmed": request.Confirm}
	if !request.Confirm {
		s.preview = checkinPreview{id: rand.Text(), issued: now, version: version}
		response["previewId"] = s.preview.id
	}
	if request.Confirm && result.HasRecord {
		response["review"] = result.Record
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleConfigs(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg.Load()
	items := []map[string]any{}
	for _, spec := range config.AllowedKeys {
		value, exists := cfg.FileValue(spec.Key)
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
	writeJSON(w, http.StatusOK, map[string]any{"env_file": cfg.EnvFile, "items": items})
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
	if !readJSON(w, r, &request) {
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
	s.mu.Lock()
	staged := s.cfg.Load().Clone()
	err := staged.Apply(updates, remove)
	if err == nil {
		s.cfg.Store(staged)
	}
	s.mu.Unlock()
	if err != nil {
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
	inspection := schedule.Inspect(s.cfg.Load())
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
	if !readJSON(w, r, &request) {
		return
	}
	reason := strings.TrimSpace(request.Reason)
	if reason == "" {
		reason = config.DefaultMonthlyReapplyReason
	}
	cfg := s.cfg.Load()
	options := flow.MonthlyOptions{
		History: flow.NewMonthlyHistory(cfg), Month: strings.TrimSpace(request.Month), Reason: reason,
		DryRun: true, Now: s.now(),
	}
	if err := options.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token := cfg.Token
	valid, detail := auth.TokenIsValid(cfg, token, false)
	if !valid {
		writeError(w, http.StatusUnauthorized, "未登录："+detail)
		return
	}
	report, err := flow.ReapplyMonth(r.Context(), s.monthlyClient(cfg, token), options)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": report})
}

func (s *Server) todayState(ctx context.Context, cfg *config.Config) (*config.Config, map[string]any, error) {
	cfg, valid, reason := s.ensureToken(ctx, cfg)
	if !valid {
		return nil, nil, fmt.Errorf("未登录：%s", reason)
	}
	state, err := s.stateFor(ctx, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("查询考勤状态失败: %w", err)
	}
	return cfg, state, nil
}

func (s *Server) ensureToken(ctx context.Context, cfg *config.Config) (*config.Config, bool, string) {
	valid, reason := auth.TokenIsValid(cfg, cfg.Token, false)
	if valid || auth.CheckIdentity(cfg) != nil || !auth.HasCredential(cfg) {
		return cfg, valid, reason
	}
	// 仅过期凭据的续期相互等待，复用先完成的登录结果。
	select {
	case s.renewing <- struct{}{}:
		defer func() { <-s.renewing }()
	case <-ctx.Done():
		return cfg, false, "请求已取消"
	}
	current := s.cfg.Load()
	if current.Phone != cfg.Phone || current.Password != cfg.Password {
		return cfg, false, "登录信息已变化，请重新操作"
	}
	if current.Token != cfg.Token {
		valid, reason = auth.TokenIsValid(current, current.Token, false)
		return current, valid, reason
	}
	// 登录会回填组织信息，成功落盘后才能发布到其他请求。
	candidate := cfg.Clone()
	_, newToken, err := s.loginForToken(ctx, candidate)
	if ctx.Err() != nil {
		return cfg, false, "请求已取消"
	}
	if newToken == "" || (err != nil && !auth.ContactSyncFailed(newToken, err)) {
		return cfg, false, "续期失败，请重新登录"
	}
	if err := s.saveLogin(candidate, newToken); err != nil {
		return cfg, false, "保存 token 失败: " + err.Error()
	}
	return candidate, true, "token 已续期"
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
