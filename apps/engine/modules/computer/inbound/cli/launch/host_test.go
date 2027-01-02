package launch

import (
	"context"
	"errors"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/pkg/profile"
)

// application records what a host asks of one opened application.
type application struct {
	steps   []string
	methods error
	closed  error
}

func (a *application) Methods() (string, error) {
	a.steps = append(a.steps, "methods")
	return "native", a.methods
}

func (a *application) Close() error {
	a.steps = append(a.steps, "close")
	return a.closed
}

func TestHostServesTheZeroSetWithoutALaunch(t *testing.T) {
	served, failed := []string{}, errors.New("serve failed")
	err := Host(context.Background(), (*testLaunch)(nil), "generation", func(context.Context, testLaunch, string) (*application, error) {
		t.Fatal("an absent launch opened an application")
		return nil, nil
	}, func(methods string) error {
		served = append(served, methods)
		return failed
	})
	if err != failed || !slices.Equal(served, []string{""}) {
		t.Fatal(err, served)
	}
}

func TestHostClosesEveryOpenedApplication(t *testing.T) {
	opening, methods, serving, closing := errors.New("open"), errors.New("methods"), errors.New("serve"), errors.New("close")
	for name, c := range map[string]struct {
		open    error
		methods error
		serve   error
		closed  error
		steps   []string
		want    []error
	}{
		"served":       {steps: []string{"open", "methods", "serve native", "close"}},
		"open-refused": {open: opening, steps: []string{"open"}, want: []error{opening}},
		"methods-failed": {
			methods: methods,
			closed:  closing,
			steps:   []string{"open", "methods", "close"},
			want:    []error{methods, closing},
		},
		"serve-failed": {
			serve: serving,
			steps: []string{"open", "methods", "serve native", "close"},
			want:  []error{serving},
		},
		"close-failed": {
			closed: closing,
			steps:  []string{"open", "methods", "serve native", "close"},
			want:   []error{closing},
		},
	} {
		launch := checkedLaunch()
		ctx := context.WithValue(context.Background(), struct{}{}, name)
		a := &application{
			methods: c.methods,
			closed:  c.closed,
		}
		err := Host(ctx, &launch, "generation", func(got context.Context, l testLaunch, generation string) (*application, error) {
			if got != ctx || l != launch || generation != "generation" {
				t.Fatal(name, "opened with other values")
			}
			a.steps = append(a.steps, "open")
			return a, c.open
		}, func(methods string) error {
			a.steps = append(a.steps, "serve "+methods)
			return c.serve
		})
		if !slices.Equal(a.steps, c.steps) {
			t.Fatal(name, a.steps)
		}
		if (err == nil) != (len(c.want) == 0) {
			t.Fatal(name, err)
		}
		for _, want := range c.want {
			if !errors.Is(err, want) {
				t.Fatal(name, "lost", want, err)
			}
		}
	}
}

func TestOfferAsksOnlyAReadyApplication(t *testing.T) {
	methods := func(a *application) (string, error) { return a.Methods() }
	for name, c := range map[string]struct {
		application *application
		ready       bool
	}{
		"absent":    {ready: true},
		"not-ready": {application: &application{}},
	} {
		offered, err := Offer(c.application, func(*application) bool { return c.ready }, methods)
		if offered != "" || err == nil || err.Error() != "native_runtime_unavailable" || c.application != nil && c.application.steps != nil {
			t.Fatal(name, offered, err)
		}
	}
	a := &application{}
	if offered, err := Offer(a, func(*application) bool { return true }, methods); offered != "native" || err != nil {
		t.Fatal(offered, err)
	}
}

func TestHostReportsUnknownBeforeContention(t *testing.T) {
	busy := syscall.EWOULDBLOCK
	cleanup := profile.Fail(profile.CleanupUnknown)
	for _, tc := range []struct {
		mode  string
		cause error
		want  string
	}{
		{"normal", busy, "PROFILE_IN_USE"},
		{"fresh", busy, "FRESH_SESSION_CLAIM_BUSY"},
		{"fresh", errors.Join(busy, cleanup), "PROFILE_CLEANUP_UNKNOWN"},
		{"normal", errors.Join(profile.Fail(profile.Invalid), busy, cleanup), "PROFILE_CLEANUP_UNKNOWN"},
		{"fresh", errors.Join(busy, failure.New(failure.Unknown, "unknown")), "STARTUP_UNCONFIRMED"},
	} {
		launch := checkedLaunch()
		launch.StartupMode = tc.mode
		err := Host(context.Background(), &launch, "generation", func(context.Context, testLaunch, string) (*application, error) {
			return nil, tc.cause
		}, func(string) error { t.Fatal("served"); return nil })
		var rejected *openingFailure
		if !errors.As(err, &rejected) || rejected.code != tc.want {
			t.Error(tc.mode, err, rejected)
		}
	}
}

func TestReadyNeedsAnOpenHostAndEveryLiveEntry(t *testing.T) {
	if Ready(true, true, true) || Ready(false, false, true) || Ready(false, true, false) || !Ready(false, true, true) {
		t.Fatal("unexpected method availability")
	}
}

func TestMergeAnswersTheConflictCode(t *testing.T) {
	join := func(sets ...string) (string, error) {
		if len(sets) == 2 && sets[0] == sets[1] {
			return "partial", errors.New("named twice")
		}
		return strings.Join(sets, "+"), nil
	}
	if got, err := Merge(join, "a", "b"); got != "a+b" || err != nil {
		t.Fatal(got, err)
	}
	if got, err := Merge(join, "a", "a"); got != "" || err == nil || err.Error() != "native_method_conflict" {
		t.Fatal(got, err)
	}
}
