package updater

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	updaterapp "github.com/legrch/farol/modules/release/app/services/updater"
	updaterdomain "github.com/legrch/farol/modules/release/domain/updater"
	"github.com/legrch/farol/transport/cli"
)

// These tests pin the behavior carried over from the former boot entries
// runClosedReleaseHelper and runLiveReleaseHelper (boot/releasehelperclosedentry.go
// and boot/releasehelperliveentry.go), which this adapter replaced.

const testID = "11111111111111111111111111111111"

// untouched fails the test if the command reads or closes standard input.
type untouched struct{ t *testing.T }

func (u untouched) Read([]byte) (int, error) { u.t.Fatal("stdin read"); return 0, nil }
func (u untouched) Close() error             { u.t.Fatal("stdin closed"); return nil }

type output struct{ bytes.Buffer }

func (*output) Close() error { return nil }

// attempts records each updater call and answers with one scripted outcome.
type attempts struct {
	calls    int
	until    time.Time
	bounded  bool
	outcome  updaterdomain.Outcome
	err      error
	none     bool
	panicked any
}

func (a *attempts) closed(ctx context.Context, cmd updaterapp.ClosedCommand) (*updaterapp.ClosedResult, error) {
	a.calls++
	a.until = cmd.Until
	_, a.bounded = ctx.Deadline()
	if a.panicked != nil {
		panic(a.panicked)
	}
	if a.none {
		return nil, a.err
	}
	return &updaterapp.ClosedResult{Outcome: a.outcome}, a.err
}

func (a *attempts) live(ctx context.Context, cmd updaterapp.LiveCommand) (*updaterapp.LiveResult, error) {
	a.calls++
	a.until = cmd.Until
	_, a.bounded = ctx.Deadline()
	if a.panicked != nil {
		panic(a.panicked)
	}
	if a.none {
		return nil, a.err
	}
	return &updaterapp.LiveResult{Outcome: a.outcome}, a.err
}

var epoch = time.Unix(1_800_000_000, 0)

func commands(a *attempts) map[string]cli.Command {
	deps := Dependencies{Closed: a.closed, Live: a.live, Now: func() time.Time { return epoch }}
	return map[string]cli.Command{ClosedName: NewClosed(deps), LiveName: NewLive(deps)}
}

func TestCommandNames(t *testing.T) {
	if ClosedName != "run-closed-release-helper" || LiveName != "run-live-release-helper" {
		t.Fatal("a command name changed")
	}
	for name, c := range commands(&attempts{}) {
		if c.Name != name || c.Run == nil {
			t.Fatalf("%s: %+v", name, c)
		}
	}
}

// Any argument is refused with the usage line and exit 2 before the updater,
// a descriptor or stdout is touched.
func TestCommandRefusesAnyArgument(t *testing.T) {
	for name := range commands(&attempts{}) {
		for _, args := range [][]string{{"x"}, {""}, {"--build-id", "x"}, {"--pid", "1"}, {"closed"}} {
			a := &attempts{}
			var out output
			var diagnostics bytes.Buffer
			if code := commands(a)[name].Run(args, untouched{t}, &out, &diagnostics); code != 2 || out.Len() != 0 || a.calls != 0 || diagnostics.String() != "usage: farol "+name+"\n" {
				t.Fatalf("%s %q: code %d out %q diagnostics %q calls %d", name, args, code, out.String(), diagnostics.String(), a.calls)
			}
		}
	}
}

// One attempt under the entry budget counted from the process start, with no
// other deadline; its outcome is written once, unchanged, with the exit its
// kind selects.
func TestCommandWritesTheOneOutcome(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outcome updaterdomain.Outcome
		line    string
		exit    int
	}{
		{"succeeded", updaterdomain.Executed(testID, "verified", ""), `{"phase": "verified", "operationId": "` + testID + `"}` + "\n", 0},
		{"result-code", updaterdomain.Executed(testID, "rolled_back", "target_verification"), `{"phase": "rolled_back", "error": "target_verification", "operationId": "` + testID + `"}` + "\n", 70},
		{"refused", updaterdomain.Refusal(testID, "prepared", "staged_changed"), `{"phase": "prepared", "error": "staged_changed", "operationId": "` + testID + `"}` + "\n", 70},
		{"sent", updaterdomain.Sent("", testID, "refused", "digest"), `{"phase": "refused", "error": "digest", "operationId": "` + testID + `"}` + "\n", 70},
		{"unknown", updaterdomain.Lost(testID), `{"phase": "unknown", "error": "internal", "operationId": "` + testID + `"}` + "\n", 79},
		{"unknown-without-id", updaterdomain.Lost(""), `{"phase": "unknown", "error": "internal"}` + "\n", 79},
	} {
		for name := range commands(&attempts{}) {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				a := &attempts{outcome: tc.outcome}
				var out output
				var diagnostics bytes.Buffer
				code := commands(a)[name].Run(nil, untouched{t}, &out, &diagnostics)
				if code != tc.exit || out.String() != tc.line || diagnostics.Len() != 0 || a.calls != 1 {
					t.Fatalf("code %d out %q diagnostics %q calls %d", code, out.String(), diagnostics.String(), a.calls)
				}
				if !a.until.Equal(epoch.Add(600*time.Second)) || a.bounded {
					t.Fatalf("bound %v bounded %t", a.until, a.bounded)
				}
			})
		}
	}
}

// A panic, an error or a missing result is unknown without an operation ID.
func TestCommandUnknownWithoutAnOutcome(t *testing.T) {
	unknown := `{"phase": "unknown", "error": "internal"}` + "\n"
	for name, a := range map[string]func() *attempts{
		"panic": func() *attempts { return &attempts{panicked: "boom"} },
		"error": func() *attempts {
			return &attempts{err: errors.New("private"), outcome: updaterdomain.Executed(testID, "verified", "")}
		},
		"none":           func() *attempts { return &attempts{none: true} },
		"none-and-error": func() *attempts { return &attempts{none: true, err: errors.New("private")} },
	} {
		for command := range commands(&attempts{}) {
			spy := a()
			var out output
			code := commands(spy)[command].Run(nil, untouched{t}, &out, &bytes.Buffer{})
			if code != 79 || out.String() != unknown || spy.calls != 1 || strings.Contains(out.String(), "private") {
				t.Fatalf("%s %s: code %d out %q calls %d", name, command, code, out.String(), spy.calls)
			}
		}
	}
}

// The budget covers every desktop wait plus execution (see the domain
// EntryBudget), and refusing an argument never waits on it.
func TestCommandRefusalNeverWaitsOnTheBudget(t *testing.T) {
	before := time.Now()
	deps := Dependencies{Now: time.Now}
	for _, c := range []cli.Command{NewClosed(deps), NewLive(deps)} {
		if code := c.Run([]string{"x"}, untouched{t}, &output{}, &bytes.Buffer{}); code != 2 {
			t.Fatal("extra argv accepted", code)
		}
	}
	if time.Since(before) > time.Second {
		t.Fatal("refusal waited on the budget")
	}
}
