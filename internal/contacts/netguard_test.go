package contacts

import (
	"net/http"
	"os"
	"qmc-attendance/internal/netguard"
	"testing"
)

func TestMain(m *testing.M) {
	http.DefaultTransport = netguard.Deny(http.DefaultTransport)
	os.Exit(m.Run())
}
