package web

import (
	"os"
	"testing"

	"qmc-attendance/internal/netguard"
)

func TestMain(m *testing.M) {
	os.Exit(netguard.RunIsolated(m.Run))
}
