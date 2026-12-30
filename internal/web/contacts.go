package web

import (
	"crypto/rand"
	"errors"
	"mime"
	"net/http"
	"strings"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

func readDirectory(writer http.ResponseWriter, cfg *config.Config) *contacts.Snapshot {
	reader, err := contacts.OpenReader(cfg.ContactPath())
	if errors.Is(err, contacts.ErrNoData) {
		writeError(writer, http.StatusNotFound, "暂无通讯录数据，请先运行 qmc login 或 qmc contacts --refresh")
		return nil
	}
	if err != nil {
		writeError(writer, http.StatusInternalServerError, "打开本地通讯录失败")
		return nil
	}
	defer reader.Close()
	snapshot, err := reader.LoadFor(cfg)
	if err != nil {
		writeError(writer, http.StatusInternalServerError, "读取本地通讯录失败")
		return nil
	}
	return snapshot
}

// 列表与后续单人操作绑定同一身份。只向浏览器发送随机标识。
type directoryScope struct {
	path, org, self, key string
}

// 在同一把锁内取出账号和标识，后续 SQLite 读写始终使用该账号的路径。
func (s *Server) directoryConfig() (*config.Config, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.cfg.Load()
	path := cfg.ContactPath()
	if s.directory.path != path || s.directory.org != cfg.OrgID || s.directory.self != cfg.OwnContactID || s.directory.key == "" {
		s.directory = directoryScope{path, cfg.OrgID, cfg.OwnContactID, rand.Text()}
	}
	return cfg, s.directory.key
}

func (s *Server) handleContacts(w http.ResponseWriter, r *http.Request) {
	cfg, scope := s.directoryConfig()
	snapshot := readDirectory(w, cfg)
	if snapshot == nil {
		return
	}
	payload := snapshot.DirectoryPayload(false)
	payload["scope"] = scope
	writeJSON(w, http.StatusOK, payload)
}

type phoneRequest struct {
	Scope  string `json:"scope"`
	ID     string `json:"id"`
	Action string `json:"action"`
}

const directoryChanged = "账号或通讯录已变化，请刷新组织架构"

// 同步时主组织就是部门树的根，未分配部门的联系人也会挂到根上。
func phoneMember(cfg *config.Config, snapshot *contacts.Snapshot, id string) (contacts.Person, bool) {
	roots := snapshot.Tree()
	if len(roots) != 1 || roots[0].DepartmentID != cfg.OrgID {
		return contacts.Person{}, false
	}
	var target contacts.Person
	var selfFound bool
	for _, person := range snapshot.MembersOf(cfg.OrgID, true) {
		if person.ContactID == cfg.OwnContactID {
			selfPhone := strings.TrimSpace(person.PhoneNumber)
			selfFound = selfPhone == "" || selfPhone == strings.TrimSpace(cfg.Phone) || selfPhone == contacts.MaskPhone(cfg.Phone)
		}
		if person.ContactID == id {
			target = person
		}
	}
	return target, selfFound && target.ContactID != "" && !target.EncryptFlag
}

func (s *Server) handlePhone(w http.ResponseWriter, r *http.Request) {
	var req phoneRequest
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.URL.RawQuery != "" || err != nil || mediaType != "application/json" {
		writeError(w, http.StatusBadRequest, "请指定单个联系人和有效操作")
		return
	}
	if !readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.ID) == "" || (req.Action != "fetch" && req.Action != "reveal") {
		writeError(w, http.StatusBadRequest, "请指定单个联系人和有效操作")
		return
	}
	cfg, scope := s.directoryConfig()
	if req.Scope != scope {
		writeError(w, http.StatusConflict, directoryChanged)
		return
	}
	if strings.TrimSpace(cfg.Phone) == "" || strings.TrimSpace(cfg.OrgID) == "" || strings.TrimSpace(cfg.OwnContactID) == "" {
		writeError(w, http.StatusForbidden, "请先登录并配置组织和本人联系人 ID")
		return
	}
	snapshot := readDirectory(w, cfg)
	if snapshot == nil {
		return
	}
	person, ok := phoneMember(cfg, snapshot, req.ID)
	if !ok {
		// 本地校验失败统一提示，避免暴露联系人是否在册。
		writeError(w, http.StatusForbidden, "本地身份或通讯录校验未通过")
		return
	}
	phone := strings.TrimSpace(person.PhoneNumber)
	if req.Action == "reveal" {
		if phone == "" || strings.Contains(phone, "*") {
			writeError(w, http.StatusForbidden, "本地缓存中没有完整手机号")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"phone": phone})
		return
	}
	if phone == "" {
		phone = s.fetchPhone(w, r, cfg, req, person)
		if phone == "" {
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"phone": contacts.MaskPhone(phone)})
}

func (s *Server) fetchPhone(w http.ResponseWriter, r *http.Request, cfg *config.Config, req phoneRequest, original contacts.Person) string {
	fetch, err := s.prepareDetails(r.Context(), cfg.Clone())
	if err != nil || fetch == nil {
		writeError(w, http.StatusUnauthorized, "无法获取手机号，请检查登录账号和密码")
		return ""
	}
	detail, err := fetch(req.ID)
	// 详情请求期间，另一个进程可能切换账号或刷新通讯录。
	if r.Context().Err() != nil {
		return ""
	}
	refreshErr := s.refreshConfig()
	_, scope := s.directoryConfig()
	if refreshErr != nil || req.Scope != scope {
		writeError(w, http.StatusConflict, directoryChanged)
		return ""
	}
	if errors.Is(err, contacts.ErrDetailForbidden) || errors.Is(err, api.ErrSealForbidden) {
		writeError(w, http.StatusForbidden, "服务端拒绝了手机号查询请求")
		return ""
	}
	if err != nil || detail == nil {
		writeError(w, http.StatusBadGateway, "获取手机号失败，请稍后重试")
		return ""
	}
	if detail.UserID == "" || detail.OrgID == "" {
		writeError(w, http.StatusForbidden, "联系人详情不完整，无法核对身份")
		return ""
	}
	if detail.UserID != req.ID || detail.OrgID != cfg.OrgID {
		writeError(w, http.StatusForbidden, "联系人详情与当前通讯录不匹配")
		return ""
	}
	// 与 CLI 一样优先取 phone，缺失时取 phoneNumber。详情标记只用于解释缺号。
	phone := strings.TrimSpace(detail.Phone)
	if phone == "" {
		phone = strings.TrimSpace(detail.PhoneNumber)
	}
	if !usablePhone(phone) {
		hidden := strings.TrimSpace(detail.HidePhone)
		switch {
		case strings.Contains(phone, "*") || strings.Contains(hidden, "*"):
			writeError(w, http.StatusForbidden, "返回的手机号已脱敏")
		case hidden != "" && hidden != "0" && hidden != "false":
			writeError(w, http.StatusForbidden, "联系人详情带有隐藏标记，无法显示手机号")
		case detail.EncryptFlag:
			writeError(w, http.StatusForbidden, "详情含加密标记，暂无法确认手机号是否可显示")
		case phone != "":
			writeError(w, http.StatusForbidden, "返回的手机号格式无法识别")
		default:
			writeError(w, http.StatusNotFound, "该联系人未提供手机号")
		}
		return ""
	}
	snapshot := readDirectory(w, cfg)
	if snapshot == nil {
		return ""
	}
	if person, ok := phoneMember(cfg, snapshot, req.ID); !ok || strings.TrimSpace(person.PhoneNumber) != "" {
		writeError(w, http.StatusConflict, directoryChanged)
		return ""
	}
	detail.Phone = phone
	if _, err := original.ResolvePhoneNumber(detail, cfg); err != nil {
		writeError(w, http.StatusInternalServerError, "手机号缓存失败，请重试")
		return ""
	}
	return phone
}

// 排除掩码、密文等非号码内容，保留常见区号和分隔符。
func usablePhone(phone string) bool {
	digits := 0
	for _, ch := range strings.TrimPrefix(phone, "+") {
		switch {
		case ch >= '0' && ch <= '9':
			digits++
		case ch == ' ' || ch == '-' || ch == '(' || ch == ')':
		default:
			return false
		}
	}
	return digits >= 8 && digits <= 15
}
