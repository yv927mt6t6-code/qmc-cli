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
	Use           string
	Sets          []string
	ShowSecrets   bool
	Addr          string
	Dept          string
	Search        string
	LookupPhone   string
	Recursive     bool
	Refresh       bool
	ShowPhone     bool
	SyncPhones    bool
	ReadOnly      bool
	Month         string
	Days          int
	SkipDetails   bool
	Date          string
	Shift         string
	ShiftTime     string
	Reason        string
	ReasonSet     bool
	FormModel     string
	FetchForm     bool
	Preview       bool
	ProcessCode   string
	NodeDtos      string
	Confirm       bool
	Submit        bool
}
