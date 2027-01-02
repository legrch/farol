package drain

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// owners are the steps of one run, each of which records that it ran. A step
// named in fail answers with its own name as the failure.
type owners struct {
	ran      []string
	fail     map[string]bool
	contexts map[string]context.Context
	told     []error
	bounds   []time.Duration
	closed   bool
	failure  error
}

type cleanRetirement struct {
	repoport.CleanRetirement
}

func failing(names ...string) *owners {
	o := &owners{
		fail:     map[string]bool{},
		contexts: map[string]context.Context{},
	}
	for _, name := range names {
		o.fail[name] = true
	}
	return o
}

func (o *owners) step(name string) Step {
	return func(ctx context.Context) error {
		o.ran = append(o.ran, name)
		o.contexts[name] = ctx
		if o.fail[name] {
			return errors.New(name)
		}
		return nil
	}
}

func (o *owners) capability() *Capability {
	return New(o.dependencies())
}

func (o *owners) dependencies() Deps {
	return Deps{
		// One run, whose failure every later caller receives.
		Run:       o,
		Deadlines: o,
		Listener:  o,
		History:   History{Revoke: o.step("history.revoke")},
		Lifetime:  Lifetime{Cancel: o.step("lifetime.cancel")},
		Handoff: Handoff{
			Settle: o.step("handoff.settle"),
			Retire: o.step("handoff.retire"),
		},
		Guide: Guide{
			Seal:  o.step("guide.seal"),
			Close: o.step("guide.close"),
		},
		Local:      Local{Stop: o.step("local.stop")},
		Connection: Connection{Close: o.step("connection.close")},
		Settings: Settings{
			StopOwnWork: o.step("settings.stopownwork"),
			Retire:      o.step("settings.retire"),
		},
		Publication: Publication{
			Withdraw: o.step("publication.withdraw"),
			Freeze:   o.step("publication.freeze"),
		},
		Delivery:  Delivery{Freeze: o.step("delivery.freeze")},
		Processes: Processes{Drain: o.step("processes.drain")},
		Mutations: Mutations{Retire: o.step("mutations.retire")},
		Connector: Connector{Shutdown: o.step("connector.shutdown")},
		Chat: Chat{
			Freeze: o.step("chat.freeze"),
			Retire: func(ctx context.Context) (repoport.CleanRetirement, error) {
				if err := o.step("chat.retire")(ctx); err != nil {
					return cleanRetirement{}, err
				}
				return cleanRetirement{}, nil
			},
		},
		Browser:  Browser{Quiesce: o.step("browser.quiesce")},
		Contexts: Contexts{Seal: o.step("contexts.seal")},
		Tabs:     Tabs{Close: o.step("tabs.close")},
		Results:  Results{Close: o.step("results.close")},
		Journal:  Journal{Close: o.step("journal.close")},
		Tunnel:   Tunnel{Close: o.step("tunnel.close")},
		Store:    Store{Close: o.step("store.close")},
		Claims: Claims{
			Handoff:   o.step("claims.handoff"),
			Session:   o.step("claims.session"),
			Mutations: o.step("claims.mutations"),
		},
		Profile: Profile{Close: o.step("profile.close")},
	}
}

func (o *owners) requireRan(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(o.ran, want) {
		t.Errorf("ran %q\nwant %q", o.ran, want)
	}
}

// A step that was not given fails every ending: nothing is told as ended.
func TestAStepThatWasNotGivenFails(t *testing.T) {
	var told error
	c := New(Deps{
		Run:       closeRun(func(release func() error) error { return release() }),
		Deadlines: systemclock.System{},
		Listener:  stopListener(func(closed error) { told = closed }),
	})
	if retired, err := c.Retire(context.Background()); retired != nil || err != errUnnamed {
		t.Fatal("retirement", retired, err)
	}
	if err := c.Session(context.Background()); err != errUnnamed {
		t.Fatal("session", err)
	}
	if err := c.Handoff(); err != errUnnamed {
		t.Fatal("handoff", err)
	}
	if err := c.Close(); !errors.Is(err, errUnnamed) || told != err {
		t.Fatal("close", err, told)
	}
}

func TestLocalStopFailurePreventsCleanRetirement(t *testing.T) {
	unconfirmed := errors.New("local connector stop unconfirmed")
	for _, action := range []string{"close", "retire"} {
		t.Run(action, func(t *testing.T) {
			o := failing("connection.close")
			deps := o.dependencies()
			deps.Local.Stop = func(context.Context) error { return unconfirmed }
			c := New(deps)
			var err error
			if action == "close" {
				err = c.Close()
				if len(o.told) != 1 || o.told[0] != err {
					t.Fatal("stop report", o.told)
				}
			} else {
				var receipt repoport.CleanRetirement
				receipt, err = c.Retire(t.Context())
				if receipt != nil {
					t.Fatal("retirement received a clean receipt")
				}
			}
			if !errors.Is(err, unconfirmed) || !strings.Contains(err.Error(), "connection.close") {
				t.Fatal(err)
			}
		})
	}
}

func (o *owners) Close(release func() error) error {
	if !o.closed {
		o.closed, o.failure = true, release()
	}
	return o.failure
}

func (o *owners) WithTimeout(ctx context.Context, bound time.Duration) (context.Context, context.CancelFunc) {
	o.bounds = append(o.bounds, bound)
	return context.WithTimeout(ctx, bound)
}

func (o *owners) Stopped(closed error) {
	o.ran = append(o.ran, "stopped")
	o.told = append(o.told, closed)
}

func (*owners) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, end)
}

type closeRun func(func() error) error

func (f closeRun) Close(release func() error) error { return f(release) }

type stopListener func(error)

func (f stopListener) Stopped(err error) { f(err) }

func TestLocalStopJoinsBeforeConnection(t *testing.T) {
	for _, action := range []string{"close", "retire"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				o := failing()
				deps := o.dependencies()
				release := make(chan struct{})
				deps.Local.Stop = func(ctx context.Context) error {
					o.ran = append(o.ran, "local.stop")
					select {
					case <-release:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				c := New(deps)
				done := make(chan error, 1)
				go func() {
					if action == "close" {
						done <- c.Close()
						return
					}
					_, err := c.Retire(t.Context())
					done <- err
				}()
				synctest.Wait()
				time.Sleep(time.Minute)
				synctest.Wait()
				if action == "close" {
					o.requireRan(t, "history.revoke", "lifetime.cancel", "guide.seal", "local.stop")
				} else {
					o.requireRan(t, "handoff.retire", "guide.seal", "local.stop")
				}
				close(release)
				if err := <-done; err != nil || !slices.Contains(o.ran, "connection.close") {
					t.Fatal(err, o.ran)
				}
			})
		})
	}
}
