package api

import (
	"fmt"
	"qmc-attendance/internal/geo"
	"sort"
	"strconv"
	"strings"
)

// UserProfile 是从考勤接口取到的个人资料。
type UserProfile struct {
	Name    string `json:"name"`
	Phone   string `json:"phone"`
	Depart  string `json:"depart"`
	Group   string `json:"group"`
	Company string `json:"company"`
	// OrgID 是服务端返回的组织 id（userInfo.companyId），不是本地配置的值。
	OrgID string `json:"orgId"`
	// CompanyID 是组织 id 的对外 JSON 字段名，值与 OrgID 保持一致。
	CompanyID string `json:"company_id"`
	// DepartID 是本人所属部门 id；接口没有该值时保持为空，由上层补齐。
	DepartID string `json:"depart_id"`
}

// DisplayName 返回用于展示的名字。
func (p UserProfile) DisplayName() string {
	if p.Name != "" {
		return p.Name
	}
	if p.Phone != "" {
		return p.Phone
	}
	return "未知用户"
}

// Location 是一个可签到的考勤点。
type Location struct {
	Name    string  `json:"name"`
	Lng     float64 `json:"lng"`
	Lat     float64 `json:"lat"`
	Range   int     `json:"range"`
	Address string  `json:"address"`
}

// CheckinRecord 是某一场次的签到记录。
type CheckinRecord struct {
	Shift      string `json:"shift"`
	ShiftType  int    `json:"shiftType"`
	ClockTime  string `json:"clockTime"`
	ClockDate  string `json:"-"`
	DailyID    string `json:"-"`
	NormalTime string `json:"normalTime"`
	State      string `json:"state"`
	OutWork    bool   `json:"outWork"`
	Address    string `json:"address"`
	Way        string `json:"way"`
	RecordID   string `json:"recordId"`
	Offset     string `json:"offset"`
	Clocked    bool   `json:"clocked"`
}

// AttendanceStatus 是 clock/query 里「考勤状态」部分的结构化解析。
type AttendanceStatus struct {
	Info      map[string]any
	Profile   UserProfile
	Locations []Location
}

// TodaySummary 只用记录里的已签状态回答「今天还有没有要签的」，
// 不判断当前场次，也不判断时间窗口。
type TodaySummary struct {
	NeedCheckin   bool     `json:"need_checkin"`
	MissingShifts []string `json:"missing_shifts"`
	Text          string   `json:"text"`
}

// TodaySummaryOf 根据记录生成今日签到提示；没有任何未签场次时视为已完成。
func TodaySummaryOf(records []CheckinRecord) TodaySummary {
	missing := make([]string, 0)
	for _, record := range records {
		if !record.Clocked {
			missing = append(missing, record.Shift)
		}
	}
	if len(missing) == 0 {
		return TodaySummary{NeedCheckin: false, MissingShifts: missing, Text: "今日已全部完成。"}
	}
	return TodaySummary{
		NeedCheckin:   true,
		MissingShifts: missing,
		Text:          fmt.Sprintf("今日还需要签到（%s未签）。", strings.Join(missing, "、")),
	}
}

// ParseAttendanceState 一次解析 userInfo、个人资料与考勤点列表。
func ParseAttendanceState(state map[string]any) AttendanceStatus {
	info := UserInfoOf(state)
	return AttendanceStatus{
		Info:      info,
		Profile:   ParseProfile(info),
		Locations: ParseLocations(info),
	}
}

// UserInfoOf 从考勤接口的返回里取出 userInfo。
// clock/query 的结构是 result.userInfo，get/user 的 result 本身就是 userInfo。
func UserInfoOf(payload map[string]any) map[string]any {
	if info, ok := payload["userInfo"].(map[string]any); ok {
		return info
	}
	return payload
}

// ParseProfile 从 userInfo 里解析个人资料。
func ParseProfile(info map[string]any) UserProfile {
	profile := UserProfile{
		Name:      geo.StringValue(info["realname"]),
		Phone:     geo.StringValue(info["phone"]),
		Depart:    geo.StringValue(info["departName"]),
		Group:     geo.StringValue(info["groupName"]),
		Company:   geo.StringValue(info["comName"]),
		OrgID:     geo.StringValue(info["companyId"]),
		CompanyID: geo.StringValue(info["companyId"]),
		DepartID:  geo.StringValue(info["departId"]),
	}
	if profile.Name == "" {
		profile.Name = geo.StringValue(info["username"])
	}
	return profile
}

// ParseLocations 解析可签到的考勤点列表，同名围栏合并成一个。
func ParseLocations(info map[string]any) []Location {
	raw, _ := info["groupPlaceList"].([]any)
	locations := make([]Location, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		place, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := strings.TrimSpace(geo.StringValue(place["placeName"]))
		if name == "" || seen[name] {
			continue
		}
		lng, lat, ok := geo.PlaceCoords(place)
		if !ok {
			continue
		}
		seen[name] = true
		locations = append(locations, Location{
			Name:    name,
			Lng:     lng,
			Lat:     lat,
			Range:   int(geo.FloatValue(place["placeRange"], geo.DefaultPlaceRange)),
			Address: geo.StringValue(place["placeAddress"]),
		})
	}
	return locations
}

// ParseCheckinRecords 解析今天的签到记录。
func ParseCheckinRecords(state map[string]any) []CheckinRecord {
	nodes, _ := state["attCensusNodes"].([]any)
	records := make([]CheckinRecord, 0, len(nodes))
	for _, item := range nodes {
		node, ok := item.(map[string]any)
		if !ok {
			continue
		}
		shift := geo.StringValue(node["shiftTypeText"])
		if shift == "" {
			shift = fmt.Sprintf("场次%v", node["shiftType"])
		}
		stateText := stateTextOf(geo.StringValue(node["clockStateText"]))
		record := CheckinRecord{
			Shift:     shift,
			ShiftType: parseShiftType(node["shiftType"]),
			ClockTime: geo.StringValue(node["clockTime"]),
			ClockDate: geo.StringValue(node["clockDate"]), DailyID: geo.StringValue(node["dailyId"]),
			NormalTime: geo.StringValue(node["normalTime"]),
			State:      stateText,
			OutWork:    isTrue(node["outWork"]),
			Address:    geo.StringValue(node["clockAddress"]),
			Way:        clockWayText(geo.StringValue(node["clockWay"])),
			RecordID:   geo.StringValue(node["id"]),
			Clocked:    geo.StringValue(node["clockTime"]) != "",
		}
		record.Offset = offsetFromNormalText(record)
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].ShiftType < records[j].ShiftType })
	return records
}

// stateTextOf 把服务端的状态文案转成本程序的说法。
// 服务端对没签到的场次回「未打卡」，这里统一成「未签到」；
// 其余文案（「正常」「迟到」等）原样透传。
func stateTextOf(value string) string {
	if value == "" {
		return "-"
	}
	if value == "未打卡" {
		return "未签到"
	}
	return value
}

// ClockedShifts 取今天已经签到的场次记录，按场次代码索引。
func ClockedShifts(records []CheckinRecord) map[int]CheckinRecord {
	done := map[int]CheckinRecord{}
	for _, record := range records {
		if record.Clocked {
			done[record.ShiftType] = record
		}
	}
	return done
}

// RecordForSlot 取某个场次今天的签到记录；没签过返回 false。
func RecordForSlot(state map[string]any, slot int) (CheckinRecord, bool) {
	record, ok := ClockedShifts(ParseCheckinRecords(state))[slot]
	return record, ok
}

// parseShiftType 把服务端返回的场次值统一转成 int。
func parseShiftType(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case string:
		number, err := strconv.Atoi(strings.TrimSpace(typed))
		if err != nil {
			return 0
		}
		return number
	default:
		return 0
	}
}

// clockWayText 把服务端的签到方式代码转成文字。
func clockWayText(value string) string {
	switch value {
	case "0":
		return "地点签到"
	case "1":
		return "拍照签到"
	default:
		return ""
	}
}

// isTrue 把接口返回的布尔字段转成 Go 的 bool。
func isTrue(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return typed == "1" || strings.EqualFold(typed, "true")
	case float64:
		return typed != 0
	default:
		return false
	}
}

// FindLocation 按名称找考勤点：先精确匹配，再包含匹配。
func FindLocation(locations []Location, name string) (Location, bool) {
	target := strings.TrimSpace(name)
	if target == "" {
		return Location{}, false
	}
	for _, item := range locations {
		if item.Name == target {
			return item, true
		}
	}
	for _, item := range locations {
		if strings.Contains(item.Name, target) {
			return item, true
		}
	}
	return Location{}, false
}
