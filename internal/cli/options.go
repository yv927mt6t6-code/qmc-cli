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
	Person        string
	Group         string
	Message       string
	UserID        string
	GroupID       string
	MsgID         string
	MsgTime       string
	ReadOnly      bool
}
