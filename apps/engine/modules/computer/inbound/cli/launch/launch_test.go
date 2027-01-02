package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

// readSelection stands for the Task module's Codex host slot.
type readSelection struct {
	valid bool
}

func (r *readSelection) Valid() bool { return r.valid }

type shellSelection struct {
	payload string
}

type testLaunch = Launch[*readSelection, *shellSelection]

// identifier stands for the desktop wire's identifier rule.
func identifier(id string) bool { return id != "" && !strings.Contains(id, " ") }

func checkedLaunch() testLaunch {
	return testLaunch{
		OwnerID:    "owner",
		ComputerID: "computer",
		Home:       "/home",
		StoreMode:  "create",
	}
}

func TestCheckAdmitsEveryRoute(t *testing.T) {
	for name, edit := range map[string]func(*testLaunch){
		"unset startup mode": func(*testLaunch) {},
		"normal":             func(l *testLaunch) { l.StartupMode = "normal" },
		"open":               func(l *testLaunch) { l.StoreMode = "open" },
		"lifetime":           func(l *testLaunch) { l.HostLifetimeID, l.ChildLaunchID = "host", "child" },
		"mutations": func(l *testLaunch) {
			l.HostLifetimeID, l.ChildLaunchID, l.SettingsMutations = "host", "child", true
		},
		"drain": func(l *testLaunch) { l.PreviousHostDrainConfirmed = true },
		"fresh": func(l *testLaunch) { l.StartupMode, l.HostLifetimeID, l.ChildLaunchID = "fresh", "host", "child" },
		"read":  func(l *testLaunch) { l.CodexRead = &readSelection{valid: true} },
		"state": func(l *testLaunch) { l.StateDirectory = "/state" },
	} {
		l := checkedLaunch()
		edit(&l)
		if err := l.Check(context.Background(), "generation", identifier); err != nil {
			t.Error(name, err)
		}
	}
}

func TestCheckRefusesWithTheProfileBindingRefusal(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	fresh := func(l *testLaunch) { l.StartupMode, l.HostLifetimeID, l.ChildLaunchID = "fresh", "host", "child" }
	lifetime := func(l *testLaunch) { l.HostLifetimeID, l.ChildLaunchID = "host", "child" }
	for name, c := range map[string]struct {
		ctx        context.Context
		generation string
		edit       func(*testLaunch)
	}{
		"startup mode":        {edit: func(l *testLaunch) { l.StartupMode = "Fresh" }},
		"fresh with drain":    {edit: func(l *testLaunch) { fresh(l); l.PreviousHostDrainConfirmed = true }},
		"fresh without host":  {edit: func(l *testLaunch) { fresh(l); l.HostLifetimeID = "" }},
		"fresh without child": {edit: func(l *testLaunch) { fresh(l); l.ChildLaunchID = "" }},
		"invalid read":        {edit: func(l *testLaunch) { l.CodexRead = &readSelection{} }},
		"no context":          {ctx: nil, edit: func(*testLaunch) {}},
		"cancelled":           {ctx: cancelled, edit: func(*testLaunch) {}},
		"owner":               {edit: func(l *testLaunch) { l.OwnerID = "bad owner" }},
		"computer":            {edit: func(l *testLaunch) { l.ComputerID = "" }},
		"generation":          {generation: "bad generation", edit: func(*testLaunch) {}},
		"home":                {edit: func(l *testLaunch) { l.Home = "home" }},
		"state directory":     {edit: func(l *testLaunch) { l.StateDirectory = "state" }},
		"store mode":          {edit: func(l *testLaunch) { l.StoreMode = "" }},
		"host only":           {edit: func(l *testLaunch) { l.HostLifetimeID = "host" }},
		"child only":          {edit: func(l *testLaunch) { l.ChildLaunchID = "child" }},
		"bad host":            {edit: func(l *testLaunch) { lifetime(l); l.HostLifetimeID = "bad host" }},
		"bad child":           {edit: func(l *testLaunch) { lifetime(l); l.ChildLaunchID = "bad child" }},
		"mutations":           {edit: func(l *testLaunch) { l.SettingsMutations = true }},
	} {
		if c.ctx == nil && name != "no context" {
			c.ctx = context.Background()
		}
		if c.generation == "" {
			c.generation = "generation"
		}
		l := checkedLaunch()
		c.edit(&l)
		var failure *profile.Failure
		if err := l.Check(c.ctx, c.generation, identifier); !errors.As(err, &failure) || *failure != (profile.Failure{Code: profile.Invalid}) {
			t.Error(name, err)
		}
	}
}

func TestEncodedLaunchNeverCarriesShell(t *testing.T) {
	var l testLaunch
	if err := json.Unmarshal([]byte(`{"OwnerID":"owner","Shell":{}}`), &l); err != nil || l.OwnerID != "owner" || l.Shell != nil {
		t.Fatal(l, err)
	}
}

func TestSettingsComposesOnlyForAMutableProfile(t *testing.T) {
	composed, failed := 0, errors.New("composition failed")
	compose := func() error { composed++; return failed }
	l := checkedLaunch()
	if err := l.Settings(compose); err != nil || composed != 0 {
		t.Fatal("unqualified profile composed Settings", err)
	}
	l.SettingsMutations = true
	if err := l.Settings(compose); err != failed || composed != 1 {
		t.Fatal("composition answer lost", err, composed)
	}
}

func TestALaunchWithoutAStateDirectoryIsEncodedAsBefore(t *testing.T) {
	without, err := json.Marshal(checkedLaunch())
	if err != nil || bytes.Contains(without, []byte("StateDirectory")) {
		t.Fatal(string(without), err)
	}
	with := checkedLaunch()
	with.StateDirectory = "/state"
	if raw, err := json.Marshal(with); err != nil || !bytes.Contains(raw, []byte(`"StateDirectory":"/state"`)) {
		t.Fatal(string(raw), err)
	}
}

func TestStateComposesOnlyWithADirectory(t *testing.T) {
	composed, failed := []string{}, errors.New("composition failed")
	compose := func(directory string) error { composed = append(composed, directory); return failed }
	l := checkedLaunch()
	if err := l.State(compose); err != nil || len(composed) != 0 {
		t.Fatal("composed without a directory", err)
	}
	l.StateDirectory = "/state"
	if err := l.State(compose); err != failed || len(composed) != 1 || composed[0] != "/state" {
		t.Fatal("composition answer lost", err, composed)
	}
}

func TestModelHome(t *testing.T) {
	l := checkedLaunch()
	l.StateDirectory = "/state"
	l.AccountHome = "/owner"
	if l.Arguments(identifier) == nil {
		t.Fatal("account home without a build")
	}
	l.BuildEnvironment = "preview"
	if err := l.Arguments(identifier); err != nil {
		t.Fatal(err)
	}
	var got string
	l.Model(func(build, home string) { got = build + home })
	if got != "preview/owner" {
		t.Fatal(got)
	}
}

func TestOnlyFreshLaunchesClaimANewSession(t *testing.T) {
	for _, mode := range []string{"", "normal", "fresh", "Fresh"} {
		if got := (testLaunch{StartupMode: mode}).Fresh(); got != (mode == "fresh") {
			t.Fatal(mode, got)
		}
	}
}

func TestALaunchRequiresOnlyWhatItSelected(t *testing.T) {
	if got := (testLaunch{}).Required(); got != (Needs{}) {
		t.Fatalf("%+v", got)
	}
	for want, l := range map[Needs]testLaunch{
		{Session: true}:   {StartupMode: "fresh"},
		{State: true}:     {StateDirectory: "/state"},
		{Mutations: true}: {SettingsMutations: true},
		{Read: true}:      {CodexRead: &readSelection{}},
	} {
		if got := l.Required(); got != want {
			t.Fatalf("%+v, want %+v", got, want)
		}
	}
}
