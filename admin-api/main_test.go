package adminapi

import (
	"os"
	"testing"

	"github.com/git2-project/git2/internal/password"
)

// TestMain lowers the bcrypt cost for this test binary: with the real cost
// the package's tests ran close to go test's 10 minute limit under -race in
// CI (see auth-svc/main_test.go). Production keeps cost 12.
func TestMain(m *testing.M) {
	password.UseMinCostForTests()
	os.Exit(m.Run())
}
