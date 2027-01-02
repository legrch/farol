package process

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func prepareFull(t *testing.T, home, cwd, script string) clientport.Prepared {
	t.Helper()
	p := &authority.Participant{}
	p.Grant.Commands = authority.FullCommands
	snapshot := authority.Snapshot{
		Participant: p,
		Approval:    &authority.Approval{Commands: authority.FullCommands},
	}
	prepared, err := Full(t.Context(), anchorClock{}, snapshot, process.ShellInput{Command: script}, cwd, "/bin/bash", []string{"HOME=" + home, "PATH=/bin:/usr/bin"})
	if err != nil || !prepared.Seal().Full || !prepared.Seal().Write || !prepared.MatchesPolicy(snapshot) {
		t.Fatal("full preparation", err)
	}
	p.Grant.Commands = authority.WorkspaceCommands
	if prepared.MatchesPolicy(snapshot) {
		t.Fatal("downgrade still matches")
	}
	return prepared
}

func TestFullRefusesWithdrawalBeforeStart(t *testing.T) {
	home := t.TempDir()
	launch := prepareFull(t, home, home, "touch unexpected")
	request := clientport.Spawn{
		Deadline: time.Now().Add(12 * time.Hour),
		Check:    func(context.Context) error { return errors.New("withdrawn") },
	}
	if _, err := launch.Spawn(t.Context(), request); err == nil {
		t.Fatal("withdrawn launch")
	}
	request.Check = func(context.Context) error { return nil }
	if _, err := launch.Spawn(t.Context(), request); err == nil {
		t.Fatal("second attempt")
	}
	if _, err := os.Stat(filepath.Join(home, "unexpected")); !os.IsNotExist(err) {
		t.Fatal("command ran")
	}
}

func waitFull(t *testing.T, child clientport.Child) *process.Observation {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := child.(clientport.ChildCompletion).WaitForCompletion(ctx); err != nil {
		t.Fatal(err)
	}
	observed, err := child.Read(ctx, process.Window{})
	if err != nil || !observed.Waited || observed.Supervisor != process.SupervisorExited || observed.DescendantCleanup != process.CleanupUnverified {
		t.Fatal("missing or overstated supervision", err)
	}
	return observed
}

func TestFullLoginOutsideFoldersAndLoopback(t *testing.T) {
	home, cwd, outside := t.TempDir(), t.TempDir(), t.TempDir()
	must(t, os.WriteFile(filepath.Join(home, ".bash_profile"), []byte("export PATH=\"$HOME/bin:/usr/bin:/bin\"\n"), 0600))
	must(t, os.WriteFile(filepath.Join(outside, "sample"), []byte("outside"), 0600))
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1); _, _ = w.Write([]byte("loopback")) }))
	defer server.Close()
	launch := prepareFull(t, home, cwd, `printf '%s\n%s\n' "$HOME" "$PATH"; cat '`+outside+`/sample'; /usr/bin/curl -q -fsS --noproxy '*' '`+server.URL+`'`)
	request := clientport.Spawn{
		Deadline: time.Now().Add(12 * time.Hour),
		Check:    func(context.Context) error { return nil },
	}
	child, err := launch.Spawn(t.Context(), request)
	must(t, err)
	if _, err = launch.Spawn(t.Context(), request); err == nil {
		t.Fatal("duplicate start")
	}
	observed := waitFull(t, child)
	if observed.ExitCode == nil || *observed.ExitCode != 0 || hits.Load() != 1 || string(observed.Stdout) != home+"\n"+home+"/bin:/usr/bin:/bin\noutsideloopback" {
		t.Fatal("login environment, file or loopback mismatch")
	}
}

func TestFullRunningWithdrawal(t *testing.T) {
	home := t.TempDir()
	launch := prepareFull(t, home, home, "exec /bin/sleep 60")
	var withdrawn atomic.Bool
	child, err := launch.Spawn(t.Context(), clientport.Spawn{
		Deadline: time.Now().Add(time.Hour),
		Check: func(context.Context) error {
			if withdrawn.Load() {
				return errors.New("withdrawn")
			}
			return nil
		},
	})
	must(t, err)
	withdrawn.Store(true)
	if !waitFull(t, child).AuthorityLost {
		t.Fatal("withdrawal missed")
	}
}

func TestFullDeadlineIsBoundToLoginOrder(t *testing.T) {
	now := time.Now()
	order := watchdogPrepare{
		Type:        fullPrepare,
		ID:          strings.Repeat("a", 64),
		Executable:  "/bin/bash",
		Args:        []string{"-l", "-c", "true"},
		Cwd:         "/",
		Environment: map[string]string{},
		Deadline:    now.Add(12 * time.Hour).UnixMilli(),
	}
	check := func(want bool) {
		raw, err := json.Marshal(order)
		must(t, err)
		if _, ok := parseWatchdogPrepare(raw, now); ok != want {
			t.Fatal("wrong deadline or mode")
		}
	}
	check(true)
	order.Deadline++
	check(false)
	order.Deadline--
	order.Type = "prepare"
	check(false)
	order.Type = fullPrepare
	order.Args = order.Args[1:]
	check(false)
}

func TestFullMissingDirectoryBeforeSpawn(t *testing.T) {
	cwd := t.TempDir()
	launch := prepareFull(t, cwd, cwd, "true")
	seal := launch.Seal()
	must(t, os.Remove(cwd))
	checks := 0
	request := clientport.Spawn{
		Deadline: time.Now().Add(time.Hour),
		Check:    func(context.Context) error { checks++; return nil },
	}
	child, err := launch.Spawn(t.Context(), request)
	var failure *domain.NativeFailure
	if child != nil || !errors.As(err, &failure) || failure.Unknown || failure.Reason != domain.RefusalHelperPreflight || checks == 0 {
		t.Fatal("missing directory did not fail before start", err)
	}
	first := checks
	if child, err = launch.Spawn(t.Context(), request); child != nil || err == nil || checks != first || launch.Seal() != seal || launch.(*fullLaunch).retained != nil {
		t.Fatal("failed start lost its seal, retained a child or tried again")
	}
}

func TestFullWatchdogDigestMatchesReservation(t *testing.T) {
	home := t.TempDir()
	p := &authority.Participant{}
	p.Grant.Commands = authority.FullCommands
	snapshot := authority.Snapshot{
		Participant: p,
		Approval:    &authority.Approval{Commands: authority.FullCommands},
	}
	for _, input := range []process.ShellInput{{Command: "true"}, {
		Command: "true",
		Stdin:   "",
	}, {
		Command: "true",
		Stdin:   "hello",
	}} {
		prepared, err := Full(t.Context(), anchorClock{}, snapshot, input, home, "/bin/bash", []string{"HOME=" + home})
		must(t, err)
		id, err := fullDigest(copyCommand(prepared.(*fullLaunch).command))
		must(t, err)
		if id != prepared.Seal().Digest {
			t.Fatal("watchdog and reservation disagree")
		}
	}
}

func TestFullInteractiveWritesAndClosesOriginalPipe(t *testing.T) {
	home := t.TempDir()
	p := &authority.Participant{}
	p.Grant.Commands = authority.FullCommands
	snapshot := authority.Snapshot{
		Participant: p,
		Approval:    &authority.Approval{Commands: authority.FullCommands},
	}
	in := process.ShellInput{
		Command:       "exec /bin/cat",
		KeepStdinOpen: true,
	}
	launch, err := Full(t.Context(), anchorClock{}, snapshot, in, home, "/bin/bash", []string{"HOME=" + home})
	must(t, err)
	child, err := launch.Spawn(t.Context(), clientport.Spawn{
		Deadline: time.Now().Add(10 * time.Second),
		Check:    func(context.Context) error { return nil },
	})
	must(t, err)
	input := child.(*Child)
	must(t, input.Input(t.Context(), "one", false))
	must(t, input.Input(t.Context(), "two", true))
	out := waitFull(t, child)
	if string(out.Stdout) != "onetwo" || input.Input(t.Context(), "three", false) == nil {
		t.Fatal("input lost or reopened")
	}
}

func TestFullOutputOverLimitStillExitsWithTail(t *testing.T) {
	home := t.TempDir()
	launch := prepareFull(t, home, home, "/bin/dd if=/dev/zero bs=65536 count=65 2>/dev/null && printf end")
	child, err := launch.Spawn(t.Context(), clientport.Spawn{
		Deadline: time.Now().Add(20 * time.Second),
		Check:    func(context.Context) error { return nil },
	})
	must(t, err)
	observation := waitFull(t, child)
	tail, err := child.Read(t.Context(), process.Window{Tail: true})
	if err != nil || observation.ExitCode == nil || *observation.ExitCode != 0 || tail.StdoutDropped != 33*65536+3 || !strings.HasSuffix(string(tail.Stdout), "end") || tail.OutputLimitReached {
		t.Fatal("missing bounded end", err)
	}
}
