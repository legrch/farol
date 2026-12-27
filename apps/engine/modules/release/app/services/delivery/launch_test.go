package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	d "github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// The whole operation runs over real records and a real child in
// infra/native/updater/launch_test.go. Here is what needs neither.

func TestLaunchCommandIsSound(t *testing.T) {
	valid := LaunchCommand{Desktop: release.HelperSelfIdentity{PID: 2, ProcessStart: "start"}}
	for _, tc := range []struct {
		name string
		edit func(*LaunchCommand)
		want bool
	}{
		{"restart", func(*LaunchCommand) {}, true},
		{"quit", func(c *LaunchCommand) { c.Quit = true }, true},
		{"aside", func(c *LaunchCommand) { c.Presentation = "sidecar-only" }, true},
		{"quit aside", func(c *LaunchCommand) { c.Quit, c.Presentation = true, "sidecar-only" }, false},
		{"other presentation", func(c *LaunchCommand) { c.Presentation = "window" }, false},
		{"no process", func(c *LaunchCommand) { c.Desktop.PID = 0 }, false},
		{"init", func(c *LaunchCommand) { c.Desktop.PID = 1 }, false},
		{"beyond a process ID", func(c *LaunchCommand) { c.Desktop.PID = 1 << 31 }, false},
		{"no start", func(c *LaunchCommand) { c.Desktop.ProcessStart = "" }, false},
		{"long start", func(c *LaunchCommand) { c.Desktop.ProcessStart = strings.Repeat("x", 129) }, false},
	} {
		c := valid
		tc.edit(&c)
		if c.sound() != tc.want {
			t.Errorf("%s: sound is %v", tc.name, !tc.want)
		}
	}
}

type launchDouble struct {
	home     string
	unbound  bool
	parsed   func(release.HelperRequest) release.HelperRequest
	encoded  release.HelperRequest
	unlaunch bool
}

func (l *launchDouble) Select(d.Image)                       {}
func (l *launchDouble) Home(context.Context) (string, error) { return l.home, nil }
func (l *launchDouble) Available() bool                      { return !l.unlaunch }
func (l *launchDouble) Retain(context.Context, release.HelperRequest, release.HelperSelfIdentity) error {
	return nil
}
func (l *launchDouble) encode(r release.HelperRequest) ([]byte, error) {
	l.encoded = r
	if strings.HasPrefix(r.Home, "/refused") {
		return nil, errors.New("refused")
	}
	return []byte("request"), nil
}
func (l *launchDouble) BindLive(context.Context, []byte) (capability.LiveProtocol, error) {
	if l.unbound {
		return nil, errors.New("unbound")
	}
	return l, nil
}
func (l *launchDouble) Request(context.Context) (release.HelperRequest, error) {
	return l.parsed(l.encoded), nil
}
func (l *launchDouble) ConfirmLive(context.Context, []byte) (string, error) { return "", nil }
func (l *launchDouble) Refusal(context.Context, string, []byte) (updater.Outcome, error) {
	return updater.Outcome{}, nil
}

// Each refusal comes before a process exists, so it is a proof of no effect.
func TestLaunchFreezesTheRequestBeforeAnyProcess(t *testing.T) {
	op := release.Operation{ID: strings.Repeat("7", 32), Source: release.Build{Version: "1", BuildID: "s", Digest: "d"}, Target: release.Build{Version: "2", BuildID: "t", Digest: "e"}}
	for _, tc := range []struct {
		name, slot, reason, location string
		edit                         func(*launchDouble)
	}{
		{"shared", "/Applications/Farol.app", "", "shared", nil},
		{"legacy", "/Users/fixture/Applications/Farol.app", "", "legacy", nil},
		{"other place", "/Users/other/Applications/Farol.app", "helper_preflight_failed", "", nil},
		{"no launcher", "/Applications/Farol.app", "helper_lifetime_unavailable", "", func(l *launchDouble) { l.unlaunch = true }},
		{"no home", "/Applications/Farol.app", "owner_home_invalid", "", func(l *launchDouble) { l.home = "" }},
		{"not encoded", "/Applications/Farol.app", "helper_preflight_failed", "", func(l *launchDouble) { l.home = "/refused" }},
		{"not bound", "/Applications/Farol.app", "helper_preflight_failed", "", func(l *launchDouble) { l.unbound = true }},
		{"parsed otherwise", "/Applications/Farol.app", "helper_preflight_failed", "", func(l *launchDouble) {
			l.parsed = func(r release.HelperRequest) release.HelperRequest { r.PID++; return r }
		}},
		{"presented otherwise", "/Applications/Farol.app", "helper_preflight_failed", "", func(l *launchDouble) {
			l.parsed = func(r release.HelperRequest) release.HelperRequest { r.RelaunchPresentation = nil; return r }
		}},
		{"placed otherwise", "/Applications/Farol.app", "helper_preflight_failed", "", func(l *launchDouble) {
			l.parsed = func(r release.HelperRequest) release.HelperRequest { r.InstallLocation = nil; return r }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			double := &launchDouble{home: "/Users/fixture", parsed: func(r release.HelperRequest) release.HelperRequest { return r }}
			if tc.edit != nil {
				tc.edit(double)
			}
			l := launching{service: &Service{Dependencies: Dependencies{Live: Live{Protocols: double, Encode: double.encode, Account: double, Lifetime: double}}},
				cmd:    LaunchCommand{UnprepareCommand: UnprepareCommand{Slot: tc.slot}, Desktop: release.HelperSelfIdentity{PID: 9, ProcessStart: "start"}, Presentation: "sidecar-only"},
				active: t.Context(), settling: t.Context(), operation: op, staged: d.Identity{Device: "1", Inode: "2", Birth: "3"}}
			request, input, protocol, refused := l.prepare()
			if tc.reason != "" {
				if refused == nil || refused.Reason != tc.reason || input != nil || protocol != nil || refused.Launch(op.ID).Decide() != updater.NeverStarted {
					t.Fatalf("%+v", refused)
				}
				return
			}
			if refused != nil || string(input) != "request" || *request.InstallLocation != tc.location || !request.Relaunch || request.WaitSeconds != predecessorWait ||
				request.StagedIdentity.Inode != "2" || request.StagedBirth != "3" || request.PID != 9 || request.Home != "/Users/fixture" || *request.RelaunchPresentation != "sidecar-only" {
				t.Fatalf("%+v %v", request, refused)
			}
		})
	}
}

func TestLaunchNeedsEveryDependency(t *testing.T) {
	double := &launchDouble{}
	whole := Live{Process: func() client.LiveProcess { return nil }, Protocols: double, Encode: double.encode, Account: double, Clock: lateClock{}}
	if !whole.complete() {
		t.Fatal("the lifetime alone is judged by the launch")
	}
	if got, err := (&Service{Dependencies: Dependencies{Live: whole}}).Launch(t.Context(), LaunchCommand{Desktop: release.HelperSelfIdentity{PID: 9, ProcessStart: "start"}, Until: time.Now().Add(time.Hour)}); err != nil || got.Outcome != Unknown {
		t.Errorf("without an image: %+v %v", got, err)
	}
	for name, edit := range map[string]func(*Live){
		"process": func(l *Live) { l.Process = nil }, "protocols": func(l *Live) { l.Protocols = nil }, "encoder": func(l *Live) { l.Encode = nil },
		"account": func(l *Live) { l.Account = nil }, "clock": func(l *Live) { l.Clock = nil },
	} {
		live := whole
		edit(&live)
		s := &Service{Dependencies: Dependencies{Live: live, Image: double}}
		got, err := s.Launch(t.Context(), LaunchCommand{Desktop: release.HelperSelfIdentity{PID: 9, ProcessStart: "start"}, Until: time.Now().Add(time.Hour)})
		if err != nil || got.Outcome != Unknown {
			t.Errorf("without its %s: %+v %v", name, got, err)
		}
	}
}

type lateClock struct{ client.UpdaterClock }
