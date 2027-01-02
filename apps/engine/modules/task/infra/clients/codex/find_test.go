//go:build darwin || linux

package codex

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestFindStartsNothingWhereNothingRuns(t *testing.T) {
	for name, version := range map[string]string{
		"not running by its status": `echo '{"status":"notRunning"}'`,
		"a missing socket":          "exit 1",
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			if version == "exit 1" {
				if err := os.Remove(codex.ControlSocket(f.home)); err != nil {
					t.Fatal(err)
				}
			}
			f.does("version", version)
			server, found, err := f.daemon.Find(context.Background(), f.host)
			if server != (codex.Server{}) || found || err != nil || f.asked() != "version" {
				t.Error(server, found, err, f.asked())
			}
		})
	}
}

func TestFindProvesARunningServerAsEnsureDoes(t *testing.T) {
	f := standDaemon(t)
	f.does("version", f.says("running"))
	server, found, err := f.daemon.Find(context.Background(), f.host)
	ensured, ensureErr := f.ensure()
	if err != nil || ensureErr != nil || !found || server != ensured || f.asked() != "version version" {
		t.Error(server, found, err, ensured, ensureErr, f.asked())
	}
	f.inspection = codex.Inspection{
		Verified: true,
		Team:     "another",
	}
	f.write(f.release()+"/bin/codex", "another")
	if server, found, err := f.daemon.Find(context.Background(), f.host); found || server != (codex.Server{}) || refusal(err).Code != codex.DaemonIdentityMismatch {
		t.Error(server, found, err)
	}
}

func TestFindKeepsAnInconclusiveLookARefusal(t *testing.T) {
	f := standDaemon(t)
	f.does("version", "echo hello")
	if _, found, err := f.daemon.Find(context.Background(), f.host); found || refusal(err).Code != codex.DaemonStartUnknown || f.asked() != "version" {
		t.Error(found, err, f.asked())
	}
}

func TestAnEnsureThatSharedALookWithoutAServerStartsOne(t *testing.T) {
	f := standDaemon(t)
	f.does("version", f.after(waits+`echo '{"status":"notRunning"}'`))
	find := f.join(context.Background(), false)
	first, second := f.join(context.Background(), true), f.join(context.Background(), true)
	f.let()
	if got := <-find; got.found || got.err != nil {
		t.Error("find: ", got)
	}
	for _, ensured := range []<-chan answered{first, second} {
		if got := <-ensured; got.err != nil || got.server.Version != "1" {
			t.Error("ensure: ", got)
		}
	}
	if asked := f.asked(); !strings.HasPrefix(asked, "version version start version") || strings.Count(asked, "start") != 1 {
		t.Error(asked)
	}
}

func TestAnEnsureTakesAServerOrARefusalFromALook(t *testing.T) {
	for name, tc := range map[string]struct {
		status string
		code   string
	}{
		"a server":             {"running", ""},
		"an inconclusive look": {"starting", codex.DaemonStartUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			f.does("version", waits+f.says(tc.status))
			find, ensured := f.join(context.Background(), false), f.join(context.Background(), true)
			f.let()
			for _, out := range []<-chan answered{find, ensured} {
				got := <-out
				if tc.code == "" && (got.err != nil || got.server.Version != "1") || tc.code != "" && refusal(got.err).Code != tc.code {
					t.Error(got)
				}
			}
			if f.asked() != "version" {
				t.Error(f.asked())
			}
		})
	}
}

func TestAFindSharesAStartingFlight(t *testing.T) {
	for name, tc := range map[string]struct {
		start string
		code  string
		asked string
	}{
		"that brings a server": {"", "", "version start version"},
		"that fails":           {"exit 2", codex.DaemonUnavailable, "version start"},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			start := tc.start
			if start == "" {
				start = f.says("started")
			}
			f.does("start", waits+start)
			ensured := f.join(context.Background(), true)
			f.reaches("version start")
			find := f.join(context.Background(), false)
			f.let()
			<-ensured
			got := <-find
			if tc.code == "" && (!got.found || got.server.Version != "1") || tc.code != "" && (got.found || refusal(got.err).Code != tc.code) {
				t.Error(got)
			}
			if f.asked() != tc.asked {
				t.Error(f.asked())
			}
		})
	}
}

// Only a flight that a Find shared can have begun a start.
func TestFindTellsALeavingCallerWhetherAStartWasBegun(t *testing.T) {
	for name, tc := range map[string]struct {
		shares bool
		code   string
		asked  string
	}{
		"its own look":   {false, codex.DaemonUnavailable, "version"},
		"a shared start": {true, codex.DaemonStartUnknown, "version start"},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			var ensured <-chan answered
			if tc.shares {
				f.does("start", waits+f.says("started"))
				ensured = f.join(context.Background(), true)
			} else {
				f.does("version", waits)
			}
			if tc.shares {
				f.reaches(tc.asked)
			}
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			find := f.join(ctx, false)
			f.reaches(tc.asked)
			leave()
			if got := <-find; got.found || refusal(got.err).Code != tc.code {
				t.Error(got)
			}
			f.let()
			if tc.shares {
				<-ensured
			}
		})
	}
}

func TestFindBeginsNothingForAContextThatHasEnded(t *testing.T) {
	f := standDaemon(t)
	ctx, leave := context.WithCancel(context.Background())
	leave()
	if _, found, err := f.daemon.Find(ctx, f.host); found || refusal(err).Code != codex.DaemonUnavailable {
		t.Error(found, err)
	}
	f.closed()
	if f.asked() != "" {
		t.Error(f.asked())
	}
}
