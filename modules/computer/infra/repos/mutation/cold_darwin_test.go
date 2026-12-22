//go:build darwin

package mutation

import (
	"os/exec"
	"strings"
	"testing"
)

// The system tool reads the same kernel name independently of this package.
func TestReadBootSessionIsTheKernelSession(t *testing.T) {
	raw, err := exec.Command("/usr/sbin/sysctl", "-n", "kern.bootsessionuuid").Output()
	if err != nil {
		t.Fatal(err)
	}
	got, err := readBootSession()
	if err != nil || !strings.EqualFold(got, strings.TrimSpace(string(raw))) {
		t.Fatal(got, string(raw), err)
	}
}
