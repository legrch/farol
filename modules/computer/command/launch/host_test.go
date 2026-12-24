package launch

import (
	"context"
	"errors"
	"os"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/transport/cli"
)

// application records what a host asks of one opened application.
type application struct {
	steps           []string
	methods, closed error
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
		open, methods, serve, closed error
		steps                        []string
		want                         []error
	}{
		"served":         {steps: []string{"open", "methods", "serve native", "close"}},
		"open-refused":   {open: opening, steps: []string{"open"}, want: []error{opening}},
		"methods-failed": {methods: methods, closed: closing, steps: []string{"open", "methods", "close"}, want: []error{methods, closing}},
		"serve-failed":   {serve: serving, steps: []string{"open", "methods", "serve native", "close"}, want: []error{serving}},
		"close-failed":   {closed: closing, steps: []string{"open", "methods", "serve native", "close"}, want: []error{closing}},
	} {
		launch := checkedLaunch()
		ctx := context.WithValue(context.Background(), struct{}{}, name)
		a := &application{methods: c.methods, closed: c.closed}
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

// A start given up while its last step ran is closed and not served.
func TestHostClosesAnApplicationWhoseStartWasGivenUp(t *testing.T) {
	ctx, release := cli.Abandonable(func(int) { t.Error("a start under way ended the process") })
	defer release()
	self, err := os.FindProcess(os.Getpid())
	if err != nil || self.Signal(syscall.SIGTERM) != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the signal did not end the context")
	}
	launch, a := checkedLaunch(), &application{}
	err = Host(ctx, &launch, "generation", func(context.Context, testLaunch, string) (*application, error) {
		a.steps = append(a.steps, "open")
		return a, nil
	}, func(string) error {
		t.Fatal("served")
		return nil
	})
	if err != cli.ErrAbandoned || !slices.Equal(a.steps, []string{"open", "close"}) {
		t.Fatal(err, a.steps)
	}
}
