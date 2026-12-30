package analysis

import (
	"strings"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/clock"
)

// Status 是统一的考勤状态口径，异常提醒、报表、月历与导出都按它归类。
type Status string

const (
	StatusNormal     Status = "正常"   // 正常或补卡
	StatusLate       Status = "迟到"   //
	StatusEarly      Status = "早退"   //
	StatusMissing    Status = "缺卡"   // 服务端明确标记缺卡，且场次已到正常时间
	StatusLeave      Status = "请假"   //
	StatusGoOut      Status = "外出"   //
	StatusTrip       Status = "出差"   //
	StatusField      Status = "外勤"   //
	StatusPending    Status = "待生效"  // 外勤打卡待生效
	StatusInvalid    Status = "无效"   // 无效打卡
	StatusNotYet     Status = "未到时间" // 场次还没到正常时间
	StatusNotClocked Status = "未打卡"  // 今天已过正常时间但仍没有打卡记录
	StatusUnverified Status = "待核实"  // 过去日期没有打卡也没有明确结论，或状态未知
	StatusNone       Status = "无需打卡" // 当天没有需要打卡的场次
	StatusFuture     Status = "未开始"  // 晚于今天的日期

	// 仅用于按原始状态筛选场次，月历与报表仍将补卡归入正常。
	StatusCorrected Status = "补卡（正常）"
)

// 方向以服务端场次代码为准。缺失、未知或与明确文案冲突时不能据此断言缺卡。
func knownShift(record api.HistoryRecord) bool {
	switch record.ShiftType {
	case api.ShiftOnDuty:
		return !strings.Contains(record.Shift, "下班")
	case api.ShiftOffDuty:
		return !strings.Contains(record.Shift, "上班")
	}
	return false
}

// Classify 把某个日期上的一条场次记录归入统一口径。
// 缺卡只认服务端标记为缺卡且已到正常时间的场次：未来日期与还没到正常时间的不算，
// 今天正常时间缺失、无法判断的按待核实处理，不推断。
func Classify(record api.HistoryRecord, date string, now time.Time) Status {
	if !knownShift(record) {
		return StatusUnverified
	}
	switch record.ClockState {
	case api.ClockSuccess, api.ClockCorrection:
		return StatusNormal
	case api.ClockLate:
		return StatusLate
	case api.ClockLeaveEarly:
		return StatusEarly
	case api.ClockAskForLeave:
		return StatusLeave
	case api.ClockGoOut:
		return StatusGoOut
	case api.ClockBusinessTrip:
		return StatusTrip
	case api.ClockField:
		return StatusField
	case api.ClockToBeEffective:
		return StatusPending
	case api.ClockInvalid:
		return StatusInvalid
	case api.ClockMissingCard:
		due, known := slotDue(record, date, now)
		if !known {
			return StatusUnverified
		}
		if due {
			return StatusMissing
		}
		return StatusNotYet
	case api.ClockNotClockedIn:
		// 「未打卡」不等于「缺卡」：过去日期服务端没下结论的按待核实，不推断。
		if date < now.Format(time.DateOnly) {
			return StatusUnverified
		}
		due, known := slotDue(record, date, now)
		if !known {
			return StatusUnverified
		}
		if due {
			return StatusNotClocked
		}
		return StatusNotYet
	}
	return StatusUnverified
}

// slotDue 报告场次是否已经到了正常时间：过去的日期恒为已到；未来日期恒为未到；
// 今天要求正常时间可解析且当前时刻不早于它。known 为假表示正常时间缺失，无法判断。
func slotDue(record api.HistoryRecord, date string, now time.Time) (due bool, known bool) {
	today := now.Format(time.DateOnly)
	if date < today {
		return true, true
	}
	if date > today {
		return false, true
	}
	normal, err := clock.ParseClockTime(record.NormalTime)
	if err != nil {
		return false, false
	}
	current := time.Duration(now.Hour())*time.Hour + time.Duration(now.Minute())*time.Minute + time.Duration(now.Second())*time.Second
	return current >= normal, true
}

// ShiftName 只展示明确的方向，不输出缺字段时的内部占位值。
func ShiftName(record api.HistoryRecord) string {
	if !knownShift(record) {
		if record.Shift == "" {
			return "未知场次"
		}
		return record.Shift
	}
	if record.ShiftType == api.ShiftOnDuty {
		return "上班"
	}
	return "下班"
}

// statusRank 决定一天多个场次里哪个状态代表这一天，数值越小越优先。
var statusRank = map[Status]int{
	StatusMissing: 0, StatusInvalid: 1, StatusLate: 2, StatusEarly: 2, StatusUnverified: 3,
	StatusPending: 4, StatusNotClocked: 5, StatusLeave: 6, StatusGoOut: 6, StatusTrip: 6, StatusField: 6,
	StatusNormal: 7, StatusNotYet: 8, StatusNone: 9,
}

// DayStatus 取一天里最需要关注的状态作为当天状态；没有需打卡场次时是无需打卡。
func DayStatus(day api.HistoryDay, now time.Time) Status {
	if len(day.Records) == 0 {
		return StatusNone
	}
	status := StatusNone
	for _, record := range day.Records {
		if current := Classify(record, day.Date, now); statusRank[current] < statusRank[status] {
			status = current
		}
	}
	return status
}
