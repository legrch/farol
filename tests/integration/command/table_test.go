package command_test

import (
	"io"
	"regexp"
	"runtime"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/boot"
)

// applicationRoot is a function that builds the dependencies of one role.
var applicationRoot = regexp.MustCompile(`/apps/engine/boot/container\.([A-Z]\w*)$`)

// allocated counts, by root, the objects the process allocated under it so far.
func allocated(t *testing.T) map[string]int64 {
	t.Helper()
	// The profile is up to two collections old.
	runtime.GC()
	runtime.GC()
	var records []runtime.MemProfileRecord
	for size := 1024; ; size *= 2 {
		records = make([]runtime.MemProfileRecord, size)
		if n, ok := runtime.MemProfile(records, true); ok {
			records = records[:n]
			break
		}
	}
	counts := map[string]int64{}
	for _, record := range records {
		frames := runtime.CallersFrames(record.Stack())
		for more := true; more; {
			var frame runtime.Frame
			frame, more = frames.Next()
			if match := applicationRoot.FindStringSubmatch(frame.Function); match != nil {
				counts[match[1]] += record.AllocObjects
			}
		}
	}
	return counts
}

// An argument builds the dependencies of the command it selects and of no
// other. The roots are seen by what they allocate, so each root here is one
// that allocates.
func TestApplicationRunBuildsOnlyTheCommandItRuns(t *testing.T) {
	rate := runtime.MemProfileRate
	defer func() { runtime.MemProfileRate = rate }()
	runtime.MemProfileRate = 1
	for _, c := range []struct {
		args  []string
		built []string
	}{
		{nil, nil},
		{[]string{"unknown"}, nil},
		{[]string{closedReleaseHelperCommand, "unexpected"}, []string{"ReleaseClosedHelper"}},
		{[]string{liveReleaseHelperCommand, "unexpected"}, []string{"ReleaseLiveHelper"}},
		{[]string{"prepare-empty-recovery", "unexpected"}, []string{"ChatRecovery"}},
		{[]string{"discover-preserved-profile", "unexpected"}, []string{"ChatPreservation"}},
		{[]string{"inspect-native-state", "unexpected"}, []string{"ChatInspection"}},
		{[]string{"serve", "unexpected"}, nil},
	} {
		before := allocated(t)
		boot.Run(c.args, applicationUntouched{}, applicationUntouched{}, io.Discard)
		var built []string
		for name, count := range allocated(t) {
			if count > before[name] {
				built = append(built, name)
			}
		}
		slices.Sort(built)
		if !slices.Equal(built, c.built) {
			t.Errorf("boot.Run(%q) built %q, want %q", c.args, built, c.built)
		}
	}
}
