package api

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

type ApplicationState int

const (
	ApplicationUnknown ApplicationState = iota
	ApplicationExists
	ApplicationAbsent
)

type MissingSlot struct {
	NodeID      string `json:"-"`
	Target      ReapplyTarget
	Application ApplicationState
	Blocked     string
}

func monthlyEntry(node map[string]any, id string, state int) censusEntry {
	entry := censusEntry{id: id, state: state}
	if state != ClockMissingCard {
		return entry
	}
	slot := &entry.slot
	slot.NodeID = id
	shift := censusCode(node["shiftType"])
	if value, ok := node["shiftType"].(string); ok && (value == "1" || value == "2") {
		shift = parseShiftType(value)
	}
	if shift == ShiftOnDuty || shift == ShiftOffDuty {
		slot.Target.Shift = ReapplyShift(shift)
	}
	if label, ok := node["shiftTypeText"].(string); ok && label != "" {
		parsed, err := ParseReapplyShift(label)
		if err != nil || (node["shiftType"] != nil && parsed != slot.Target.Shift) {
			slot.Blocked = "班次标记冲突"
		} else {
			slot.Target.Shift = parsed
		}
	}
	normal, _ := node["normalTime"].(string)
	for _, layout := range []string{time.TimeOnly, "15:04"} {
		parsed, err := time.Parse(layout, normal)
		if err == nil && parsed.Format(layout) == normal && parsed.Second() == 0 {
			slot.Target.Time = parsed.Format("15:04")
			break
		}
	}
	switch {
	case slot.Target.Shift == 0:
		slot.Blocked = "班次未核实"
	case slot.Target.Time == "":
		slot.Blocked = "正常时间缺失或格式不支持"
	case strings.TrimSpace(id) == "":
		slot.Blocked = "缺少班次节点标识"
	case node["clockTime"] != nil && node["clockTime"] != "":
		slot.Blocked = "缺卡节点已有打卡时间"
	}
	switch node["clockStateText"] {
	case "已申请补卡", "补卡申请中", "补卡审批中", "已补卡":
		slot.Application = ApplicationExists
	}
	return entry
}

func ParseMissingSlots(groups []any, month string, now time.Time) ([]MissingSlot, bool) {
	calendar, complete := censusCalendar(groups, month, now, true, false)
	if !complete {
		return nil, false
	}
	var slots []MissingSlot
	for _, day := range calendar {
		seen := make(map[ReapplyTarget]int)
		for _, entry := range day.entries {
			if entry.state != ClockMissingCard {
				continue
			}
			slot := entry.slot
			slot.Target.Date = day.date
			if index, exists := seen[slot.Target]; exists {
				slots[index].Blocked = "相同场次和时刻对应多个节点"
				slot.Blocked = slots[index].Blocked
			}
			seen[slot.Target] = len(slots)
			slots = append(slots, slot)
		}
	}
	slices.SortStableFunc(slots, func(left, right MissingSlot) int {
		return cmp.Or(cmp.Compare(left.Target.Date, right.Target.Date),
			cmp.Compare(left.Target.Time, right.Target.Time), cmp.Compare(left.Target.Shift, right.Target.Shift))
	})
	return slots, true
}
