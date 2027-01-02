package inspection

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// harness fakes every inspection port and records each effect in order, so a
// test pins the exact acquisition, effect and close sequence.
type harness struct {
	terminals []handoff.Terminal
	fail      map[string]error
	events    []string
	// now is the service's clock; nil is the wall clock.
	now func() time.Time
}

func (h *harness) record(event string) error {
	h.events = append(h.events, event)
	return h.fail[event]
}

var (
	profile = recovery.RecoveryProfile{
		ProfileID: "profile",
		Root:      "/synthetic/profile",
		Device:    11,
		Inode:     12,
	}
	computerRoot = recovery.RecoveryRoot{
		Path:      "/synthetic/profile/computer",
		ProfileID: "profile",
		Device:    11,
		Inode:     15,
		OwnerUID:  20,
		Mode:      0700,
	}
	chatRoot = recovery.RecoveryRoot{
		Path:      "/synthetic/profile/chat",
		ProfileID: "profile",
		Device:    11,
		Inode:     13,
		OwnerUID:  20,
		Mode:      0700,
	}
)

func (h *harness) service() *Service {
	now := h.now
	if now == nil {
		now = time.Now
	}
	return New(Deps{
		Profiles:  h,
		Stores:    h,
		Recorders: h,
		BuildID:   "build",
		Now:       now,
	})
}

// Profiles and the qualified profile.
func (h *harness) Qualify(recovery.RecoveryProfile) (clientport.QualifiedRecoveryProfile, error) {
	if err := h.record("qualify"); err != nil {
		return nil, err
	}
	return qualified{h}, nil
}

type qualified struct {
	h *harness
}

func (q qualified) Roots() (*clientport.RootsResult, error) {
	return &clientport.RootsResult{
		Computer: computerRoot,
		Chat:     chatRoot,
	}, q.h.fail["roots"]
}

func (q qualified) Close() error { return q.h.record("profile close") }

type handoffStore struct {
	repoport.HandoffStore
	h *harness
}

func (s handoffStore) FenceHandoffs(context.Context) error { return s.h.record("fence") }
func (s handoffStore) Close() error                        { return s.h.record("store close") }

func (h *harness) OpenHandoffs(context.Context, repoport.OpenHandoffsParams) (repoport.RecoveryHandoffStore, error) {
	if err := h.record("store"); err != nil {
		return nil, err
	}
	return handoffStore{h: h}, nil
}

// Recorders.
type recorder struct {
	h *harness
}

func (h *harness) Open(repoport.HandoffStore) (capabilityport.HandoffRecorder, error) {
	if err := h.record("recorder"); err != nil {
		return nil, err
	}
	return recorder{h}, nil
}

func (r recorder) ObserveTerminal(ctx context.Context, terminal handoff.Terminal, confirm func(context.Context) error) error {
	r.h.terminals = append(r.h.terminals, terminal)
	if err := r.h.record("observe"); err != nil {
		return err
	}
	if err := confirm(ctx); err != nil || ctx.Err() != nil {
		return errors.Join(domain.ErrHandoffUnknown, err, ctx.Err(), r.h.record("fence"))
	}
	if err := r.h.record("finalize"); err != nil {
		return errors.Join(domain.ErrHandoffUnknown, err)
	}
	return nil
}

func requireEvents(t *testing.T, h *harness, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(h.events, want) {
		t.Fatalf("events\n got %s\nwant %s", strings.Join(h.events, ", "), strings.Join(want, ", "))
	}
}

func TestHandoffCodesAreTheDomainCodes(t *testing.T) {
	if domain.ErrHandoffRefused.Error() != "CHAT_HANDOFF_REFUSED" || domain.ErrHandoffInvalid.Error() != "CHAT_HANDOFF_INVALID" || domain.ErrHandoffUnknown.Error() != "CHAT_HANDOFF_UNKNOWN" {
		t.Fatal("handoff codes changed")
	}
}
