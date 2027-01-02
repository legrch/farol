//go:build darwin || linux

package lifecycle

import (
	"errors"
	"testing"

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
)

func TestAConnectionThatEndsWithoutLeavingKeepsItsMarker(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c := p.connect(t)
	expect(t, c.join(t, a), "ok")
	p.stop(t)
	if err := p.confirm(); err == nil {
		t.Fatal("a Stop was confirmed over a joined member")
	}
	c.end()
	if err := p.confirm(); err != nil {
		t.Fatal(err)
	}
	if p.instances(t) != 1 {
		t.Fatal("a member that crashed leaves its marker")
	}
	// A connection that never joined ends without one.
	p.connect(t).end()
	if p.instances(t) != 1 {
		t.Fatal("an unjoined connection left a marker")
	}
}

// kept is a root whose departures cannot be recorded.
type kept struct {
	*lifecyclerepo.Repo
	unmark bool
	sync   bool
}

func (k kept) DeleteMarker(name string) error {
	if k.unmark {
		return errDisk
	}
	return k.Repo.DeleteMarker(name)
}

func (k kept) SyncDirectory() error {
	if k.sync {
		return errDisk
	}
	return k.Repo.SyncDirectory()
}

func TestAnEndedConnectionGivesTheLifetimeUpWhateverWasRecorded(t *testing.T) {
	for name, fail := range map[string]struct {
		unmark bool
		sync   bool
		leaves bool
		answer string
	}{
		"a leave whose marker stays":    {unmark: true, leaves: true, answer: "refused COMPUTER_MCP_LIFECYCLE_UNAVAILABLE"},
		"a leave that is not synced":    {sync: true, leaves: true, answer: "unknown COMPUTER_MCP_LIFECYCLE_UNCONFIRMED"},
		"a crash that cannot be synced": {sync: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := compose(t)
			p.prepare(t, a)
			repo, err := lifecyclerepo.New(p.root)
			if err != nil {
				t.Fatal(err)
			}
			lifetime, err := lifecyclecap.New(kept{repo, fail.unmark, fail.sync}, p.fence)
			if err != nil {
				t.Fatal(err)
			}
			c := over(t, owners{
				lifetime: lifetime,
				fence:    p.fence,
			})
			expect(t, c.join(t, a), "ok")
			p.stop(t)
			if fail.leaves {
				expect(t, c.leave(t, false), fail.answer)
				if err := p.confirm(); !errors.Is(err, domain.ErrLifecycleMember) {
					t.Fatal("a member that is still connected was not waited for", err)
				}
			}
			c.end()
			if err := p.confirm(); err != nil {
				t.Fatal("the ended connection kept the lifetime", err)
			}
			if fail.unmark && p.instances(t) != 1 {
				t.Fatal("the history of the member is gone")
			}
		})
	}
}
