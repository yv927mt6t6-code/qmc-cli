package mcp

import (
	"os"
	"qmc-attendance/internal/netguard"
	"testing"
)

func TestMain(m *testing.M) {
	os.Exit(netguard.RunIsolated(m.Run))
}
