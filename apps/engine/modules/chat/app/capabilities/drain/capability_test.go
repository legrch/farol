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
)

// owners are the ports of one run, each method of which records that it ran. A
// step named in fail answers with its own name as the failure.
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

func (o *owners) step(ctx context.Context, name string) error {
	o.ran = append(o.ran, name)
	o.contexts[name] = ctx
	if o.fail[name] {
		return errors.New(name)
	}
	return nil
}

func (o *owners) CancelLifetime(ctx context.Context) error {
	return o.step(ctx, "lifetime.cancel")
}

func (o *owners) CloseProfile(ctx context.Context) error {
	return o.step(ctx, "profile.close")
}

func (o *owners) RevokeHistory(ctx context.Context) error {
	return o.step(ctx, "history.revoke")
}

func (o *owners) FreezeAdmissions(ctx context.Context) error {
	return o.step(ctx, "chat.freeze")
}

func (o *owners) QuiesceBrowser(ctx context.Context) error {
	return o.step(ctx, "browser.quiesce")
}

func (o *owners) SealContexts(ctx context.Context) error {
	return o.step(ctx, "contexts.seal")
}

func (o *owners) CloseTabs(ctx context.Context) error {
	return o.step(ctx, "tabs.close")
}

func (o *owners) CloseResults(ctx context.Context) error {
	return o.step(ctx, "results.close")
}

func (o *owners) CloseJournal(ctx context.Context) error {
	return o.step(ctx, "journal.close")
}

func (o *owners) CloseHandoffStore(ctx context.Context) error {
	return o.step(ctx, "claims.handoff")
}

func (o *owners) CloseFreshSession(ctx context.Context) error {
	return o.step(ctx, "claims.session")
}

func (o *owners) RetireJournal(ctx context.Context) (repoport.CleanRetirement, error) {
	if err := o.step(ctx, "chat.retire"); err != nil {
		return cleanRetirement{}, err
	}
	return cleanRetirement{}, nil
}

func (o *owners) SealGuide(ctx context.Context) error {
	return o.step(ctx, "guide.seal")
}

func (o *owners) CloseGuide(ctx context.Context) error {
	return o.step(ctx, "guide.close")
}

func (o *owners) WithdrawLocalCommands(ctx context.Context) error {
	return o.step(ctx, "local.commands")
}

func (o *owners) StopLocalConnector(ctx context.Context) error {
	return o.step(ctx, "local.stop")
}

func (o *owners) CloseConnection(ctx context.Context) error {
	return o.step(ctx, "connection.close")
}

func (o *owners) StopSettingsWork(ctx context.Context) error {
	return o.step(ctx, "settings.stopownwork")
}

func (o *owners) RetireSettings(ctx context.Context) error {
	return o.step(ctx, "settings.retire")
}

func (o *owners) WithdrawPublication(ctx context.Context) error {
	return o.step(ctx, "publication.withdraw")
}

func (o *owners) FreezePublication(ctx context.Context) error {
	return o.step(ctx, "publication.freeze")
}

func (o *owners) FreezeDelivery(ctx context.Context) error {
	return o.step(ctx, "delivery.freeze")
}

func (o *owners) DrainProcesses(ctx context.Context) error {
	return o.step(ctx, "processes.drain")
}

func (o *owners) RetireMutations(ctx context.Context) error {
	return o.step(ctx, "mutations.retire")
}

func (o *owners) ShutdownConnector(ctx context.Context) error {
	return o.step(ctx, "connector.shutdown")
}

func (o *owners) CloseTunnel(ctx context.Context) error {
	return o.step(ctx, "tunnel.close")
}

func (o *owners) CloseStore(ctx context.Context) error {
	return o.step(ctx, "store.close")
}

func (o *owners) CloseMutationStore(ctx context.Context) error {
	return o.step(ctx, "claims.mutations")
}

func (o *owners) SettleHandoff(ctx context.Context) error {
	return o.step(ctx, "handoff.settle")
}

func (o *owners) RetireHandoff(ctx context.Context) error {
	return o.step(ctx, "handoff.retire")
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
		Chat:      o,
		Computer:  o,
		Task:      o,
	}
}

func (o *owners) requireRan(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(o.ran, want) {
		t.Errorf("ran %q\nwant %q", o.ran, want)
	}
}

func TestLocalStopFailurePreventsCleanRetirement(t *testing.T) {
	unconfirmed := errors.New("local connector stop unconfirmed")
	for _, action := range []string{"close", "retire"} {
		t.Run(action, func(t *testing.T) {
			o := failing("connection.close")
			deps := o.dependencies()
			deps.Computer = localStop{
				owners: o,
				stop:   func(context.Context) error { return unconfirmed },
			}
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

// localStop is the Computer owners whose local connector ends as stop says.
type localStop struct {
	*owners
	stop func(context.Context) error
}

func (l localStop) StopLocalConnector(ctx context.Context) error {
	return l.stop(ctx)
}

func TestLocalStopJoinsBeforeConnection(t *testing.T) {
	for _, action := range []string{"close", "retire"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				o := failing()
				deps := o.dependencies()
				release := make(chan struct{})
				deps.Computer = localStop{
					owners: o,
					stop: func(ctx context.Context) error {
						o.ran = append(o.ran, "local.stop")
						select {
						case <-release:
							return nil
						case <-ctx.Done():
							return ctx.Err()
						}
					},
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
					o.requireRan(t, "history.revoke", "local.commands", "lifetime.cancel", "guide.seal", "local.stop")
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
