//go:build darwin

package mutation

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// Run the resource limit in a child so the test never changes the parent
// process or the owner's application. Fresh inspection streams its records with
// one descriptor open at a time, so a descriptor limit of 128 no longer refuses:
// 300 records are below the old file wall and would each have held a descriptor,
// and 5,000 are past that wall.
func TestFreshInventoryLowDescriptorLimitStreamsHistory(t *testing.T) {
	const childFlag = "FAROL_TEST_FRESH_LOW_FD_CHILD"
	if records := os.Getenv(childFlag); records != "" {
		count, err := strconv.Atoi(records)
		if err != nil {
			t.Fatal(err)
		}
		var limit unix.Rlimit
		if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
			t.Fatal(err)
		}
		if limit.Max < 128 {
			t.Skip("host hard descriptor limit is below the test limit")
		}
		limit.Cur = 128
		if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
			t.Fatal(err)
		}
		selection, entries := settledHistoryFixture(t, count)
		entries = append(entries, unsettledWriteBeyond(t, entries))
		root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
		before := settledNativeSnapshot(t, root.Path)
		r, err := New(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		unknown, inspectErr := r.InspectFreshProcesses(context.Background(), selection)
		closeErr := r.Close()
		if inspectErr != nil || !unknown || closeErr != nil {
			t.Fatalf("limited inventory must stream: unknown=%v inspect=%v close=%v", unknown, inspectErr, closeErr)
		}
		settledNativePreserved(t, root.Path, before)
		return
	}
	for _, count := range []int{300, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^TestFreshInventoryLowDescriptorLimitStreamsHistory$")
			cmd.Env = append(os.Environ(), childFlag+"="+strconv.Itoa(count))
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("low descriptor child failed: %v\n%s", err, output)
			}
			if strings.Contains(string(output), "--- SKIP:") {
				t.Skip("child could not exercise its descriptor limit")
			}
			if !strings.Contains(string(output), "--- PASS: TestFreshInventoryLowDescriptorLimitStreamsHistory") {
				t.Fatalf("child did not report the expected test result: %s", output)
			}
		})
	}
}
