package mutation

import (
	"os"
	"strings"
	"testing"
)

func TestReadBootSessionIsTheKernelSession(t *testing.T) {
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Fatal(err)
	}
	got, err := readBootSession()
	if err != nil || got != strings.TrimSpace(string(raw)) || !machineBootSession.MatchString(got) {
		t.Fatal(got, string(raw), err)
	}
}
