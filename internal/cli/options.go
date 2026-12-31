package cli

// Options 是各子命令共用的命令行参数。
type Options struct {
	DryRun        bool
	NoDelay       bool
	NoProbe       bool
	PrintOnly     bool
	JSONOut       bool
	PassStdin     bool
	Phone         string
	User          string
	Pass          string
	At            string
	ScheduleAt    string
	ScheduleForce bool
	// 以下是 qmc schedule 自动化管理用的参数。
	ScheduleDays         int
	ScheduleLast         bool
	ScheduleFailed       bool
	ScheduleToday        bool
	ScheduleTomorrow     bool
	ScheduleFrom         string
	ScheduleTo           string
	ScheduleShift        string
	ScheduleReason       string
	Use                  string
	Sets                 []string
	ShowSecrets          bool
	Addr                 string
	Dept                 string
	Search               string
	LookupPhone          string
	Recursive            bool
	Refresh              bool
	ShowPhone            bool
	OverwriteOwnID       bool
	SyncPhones           bool
	ContactsStatus       bool
	ContactsDiff         bool
	ContactsCache        bool
	ContactsConfirmClear bool
	ReadOnly             bool
	Month                string
	Days                 int
	DaysSet              bool // 命令行上显式给了 --days（用来区分「没给」与「给了 0」）
	SkipDetails          bool
	Date                 string
	Shift                string
	ShiftTime            string
	Reason               string
	ReasonSet            bool
	FormModel            string
	FetchForm            bool
	Preview              bool
	ProcessCode          string
	NodeDtos             string
	Confirm              bool
	Submit               bool
	// 以下是考勤分析（anomalies / report / calendar / export）用的参数。
	Week    string
	Year    string
	Compare bool
	Deduct  int
	NoColor bool
	Format  string
	// 以下是 qmc oa（办公只读查询）用的参数。
	OAType              string
	OAPage              int
	OASize              int
	OATitle             string
	OAFormInstID        string
	OAFormKey           string
	OAProcessInstanceID string
}
