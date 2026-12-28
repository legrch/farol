package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var errInvalid = errors.New("invalid")

func invalid() error { return errInvalid }

// closingCustody is a directory or file custody that counts its closes.
type closingCustody struct {
	closes   int
	closeErr error
	checkErr error
}

func (c *closingCustody) Check(mutation.DirectoryIdentity) error { return c.checkErr }
func (c *closingCustody) Close() error                           { c.closes++; return c.closeErr }

// removalNative records its native removals and answers err.
type removalNative struct {
	scratch, files int
	err            error
	file           store.ScratchFileCleanupRequest
}

func (n *removalNative) RemoveEmptyScratch(context.Context, store.ScratchCleanupRequest) error {
	n.scratch++
	return n.err
}
func (n *removalNative) RemoveScratchFile(_ context.Context, r store.ScratchFileCleanupRequest) error {
	n.files++
	n.file = r
	return n.err
}

// cleanupEngineDouble drives the worker once, as the owner engine does, and
// answers phase durably.
type cleanupEngineDouble struct {
	builds, calls int
	phase         string
	err           error
	buildErr      error
}

func (e *cleanupEngineDouble) engine(context.Context, uint64) (capability.SelfTestEngine, error) {
	e.builds++
	if e.buildErr != nil {
		return nil, e.buildErr
	}
	return &engineDouble{remove: func(ctx context.Context, _ string, worker store.ScratchCleanupWorkspace) (*client.SelfTestRemoval, error) {
		e.calls++
		err := worker.RemoveEmptyScratch(ctx, store.ScratchCleanupRequest{WithPublication: func(_ context.Context, publish func() error) error { return publish() }})
		if err != nil {
			return nil, err
		}
		return &client.SelfTestRemoval{Phase: e.phase, Publication: "durable"}, e.err
	}}, nil
}

func cleanupCommand(run *Run, native store.ScratchCleanupWorkspace, e *cleanupEngineDouble) CleanupScratchCommand {
	return CleanupScratchCommand{Run: run, Generation: "1", Owner: Owner{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, Native: native,
		Load: func(context.Context, mutation.Identity) (*mutation.State, error) {
			return nil, errors.New("unexpected load")
		},
		Engine: e.engine, Invalid: invalid, Unavailable: storeUnavailable}
}

func released(run *Run) bool {
	select {
	case <-run.Released():
		return true
	default:
		return false
	}
}

func TestCleanupScratchRefusesBeforeAnyEffect(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, &closingCustody{})
	native, e := &removalNative{}, &cleanupEngineDouble{phase: "completed"}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx  context.Context
		edit func(*CleanupScratchCommand)
		want error
	}{
		"no run":             {context.Background(), func(c *CleanupScratchCommand) { c.Run = nil }, errStore},
		"cancelled":          {cancelled, func(*CleanupScratchCommand) {}, errStore},
		"generation":         {context.Background(), func(c *CleanupScratchCommand) { c.Generation = "01" }, errInvalid},
		"generation too big": {context.Background(), func(c *CleanupScratchCommand) { c.Generation = "9007199254740992" }, errInvalid},
		"no native":          {context.Background(), func(c *CleanupScratchCommand) { c.Native = nil }, errStore},
		"another generation": {context.Background(), func(c *CleanupScratchCommand) { c.Generation = "2" }, errStore},
	} {
		cmd := cleanupCommand(run, native, e)
		c.edit(&cmd)
		if out, err := h.v.CleanupScratch(c.ctx, cmd); out != nil || !errors.Is(err, c.want) {
			t.Fatal(name, out, err)
		}
	}
	if _, err := h.v.CleanupScratch(context.Background(), CleanupScratchCommand{Run: run}); !errors.Is(err, ErrUnavailable) {
		t.Fatal("a command without its ports")
	}
	if e.builds != 0 || native.scratch != 0 || released(run) {
		t.Fatal("a refused cleanup reached an effect")
	}
}

func TestCleanupScratchRunsOnceAndReleasesOnlyAConfirmedCompletion(t *testing.T) {
	for _, c := range []struct {
		name      string
		phase     string
		closeErr  error
		nativeErr error
		buildErr  error
		checkErr  error
		engineErr error
		released  bool
		want      error
		response  bool
		closes    int
	}{
		{name: "completed", phase: "completed", released: true, response: true, closes: 1},
		{name: "failed", phase: "failed", response: true, closes: 1},
		{name: "close lost", phase: "completed", closeErr: errors.New("close"), want: unknownCleanup, closes: 1},
		{name: "native refusal", phase: "completed", nativeErr: authority.Fail("WORKSPACE_PATH_REFUSED", "native-workspace"), want: authority.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")},
		{name: "completed beside an error", phase: "completed", engineErr: errStore, want: errStore, response: true, closes: 1},
		{name: "engine refused", buildErr: errInvalid, want: errInvalid},
		{name: "custody lost", checkErr: errInvalid, want: errInvalid},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, context.Background())
			custody := &closingCustody{closeErr: c.closeErr, checkErr: c.checkErr}
			run := h.created(t, custody)
			native, e := &removalNative{err: c.nativeErr}, &cleanupEngineDouble{phase: c.phase, buildErr: c.buildErr, err: c.engineErr}
			out, err := h.v.CleanupScratch(context.Background(), cleanupCommand(run, native, e))
			if !sameFailure(err, c.want) || (out != nil && out.Response != nil) != c.response || custody.closes != c.closes || released(run) != c.released {
				t.Fatal("outcome", out, err, custody.closes, released(run))
			}
			if c.closes != 0 && RunFixtureOf(run).ScratchCustody != nil {
				t.Fatal("a custody whose close was attempted stayed with the run")
			}
			again, err := h.v.CleanupScratch(context.Background(), cleanupCommand(run, native, e))
			if again != nil || !errors.Is(err, errStore) || e.calls > 1 || native.scratch > 1 || custody.closes != c.closes {
				t.Fatal("cleanup repeated", again, err)
			}
		})
	}
}

var unknownCleanup = authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace")

// sameFailure compares by authority code, or by identity.
func sameFailure(err, want error) bool {
	var got, expected *authority.Failure
	if errors.As(want, &expected) {
		return errors.As(err, &got) && got.Code == expected.Code
	}
	return errors.Is(err, want)
}

func TestCleanupScratchFileRefusesWithoutItsInventory(t *testing.T) {
	for name, edit := range map[string]func(*CleanupScratchCommand){
		"no file native": func(c *CleanupScratchCommand) { c.FileNative = nil },
		"no record":      func(*CleanupScratchCommand) {},
	} {
		h := newHarness(t, context.Background())
		run := h.created(t, &closingCustody{})
		file := &closingCustody{}
		EditRun(run, func(f *RunFixture) {
			f.FixtureFileIdentity, f.FixtureFileHash, f.FixtureOperation, f.FixtureCustody = identity, "hash", "write", file
		})
		native, e := &removalNative{}, &cleanupEngineDouble{phase: "completed"}
		cmd := cleanupCommand(run, native, e)
		cmd.FileNative = native
		edit(&cmd)
		if out, err := h.v.CleanupScratch(context.Background(), cmd); out == nil || out.Response != nil || !errors.Is(err, errStore) || native.files != 0 || file.closes != 0 || released(run) {
			t.Fatal(name, out, err)
		}
	}
}

// stageOwnerFunc enters use or fails before it.
type stageOwnerFunc func(context.Context, func(context.Context, int, port.Root) error) error

func (f stageOwnerFunc) Run(ctx context.Context, use func(context.Context, int, port.Root) error) error {
	return f(ctx, use)
}

func TestRemovalsKeepOnlyAKnownNativeRefusal(t *testing.T) {
	refusal := authority.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")
	joined := errors.New("owner close")
	for _, c := range []struct {
		name   string
		owner  StageOwner
		native error
		want   error
		closes int
	}{
		{name: "removed", owner: stageOwnerFunc(func(ctx context.Context, use func(context.Context, int, port.Root) error) error {
			return use(ctx, 1, port.Root{})
		}), closes: 1},
		{name: "refused alone", native: refusal, owner: stageOwnerFunc(func(ctx context.Context, use func(context.Context, int, port.Root) error) error {
			return use(ctx, 1, port.Root{})
		}), want: refusal},
		{name: "refused beside an owner failure", native: refusal, owner: stageOwnerFunc(func(ctx context.Context, use func(context.Context, int, port.Root) error) error {
			return errors.Join(use(ctx, 1, port.Root{}), joined)
		}), want: unknownCleanup},
		{name: "lost after the callback", owner: stageOwnerFunc(func(ctx context.Context, use func(context.Context, int, port.Root) error) error {
			_ = use(ctx, 1, port.Root{})
			return joined
		}), want: unknownCleanup},
		{name: "refused before the callback", owner: stageOwnerFunc(func(context.Context, func(context.Context, int, port.Root) error) error { return joined }), want: joined},
	} {
		t.Run(c.name, func(t *testing.T) {
			directory, native := &closingCustody{}, &removalNative{err: c.native}
			scratch := &scratchRemoval{owner: c.owner, native: native, custody: directory}
			err := scratch.RemoveEmptyScratch(context.Background(), store.ScratchCleanupRequest{WithPublication: func(_ context.Context, publish func() error) error { return publish() }})
			if !sameFailure(err, c.want) || directory.closes != c.closes || scratch.closed != (c.closes == 1) || scratch.closeAttempted != (c.closes == 1) {
				t.Fatal("scratch", err, directory.closes)
			}
			directory, file, native := &closingCustody{}, &closingCustody{}, &removalNative{err: c.native}
			files := &fileRemoval{owner: c.owner, native: native, directory: directory, file: file}
			err = files.RemoveScratchFile(context.Background(), store.ScratchFileCleanupRequest{})
			if !sameFailure(err, c.want) || directory.closes != c.closes || file.closes != c.closes || files.closed != (c.closes == 1) {
				t.Fatal("file", err, directory.closes, file.closes)
			}
			if c.owner != nil && native.files == 1 && (native.file.DirectoryHold != directory || native.file.FileHold != file) {
				t.Fatal("the original handles were not forwarded")
			}
		})
	}
}

func TestRemovalsRefuseWithoutTheirParts(t *testing.T) {
	if err := (&scratchRemoval{}).RemoveEmptyScratch(context.Background(), store.ScratchCleanupRequest{}); !sameFailure(err, authority.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")) {
		t.Fatal("scratch removal without its parts", err)
	}
	if err := (&fileRemoval{}).RemoveScratchFile(context.Background(), store.ScratchFileCleanupRequest{}); !sameFailure(err, authority.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")) {
		t.Fatal("file removal without its parts", err)
	}
	lost := &closingCustody{checkErr: errInvalid}
	scratch := &scratchRemoval{owner: &ownerDouble{}, native: &removalNative{}, custody: lost}
	if err := scratch.RemoveEmptyScratch(context.Background(), store.ScratchCleanupRequest{WithPublication: func(context.Context, func() error) error { return nil }}); err != errInvalid {
		t.Fatal("removal beside a lost custody", err)
	}
	directory, file := &closingCustody{}, &closingCustody{closeErr: errInvalid}
	files := &fileRemoval{owner: &ownerDouble{}, native: &removalNative{}, directory: directory, file: file}
	if err := files.RemoveScratchFile(context.Background(), store.ScratchFileCleanupRequest{}); !sameFailure(err, unknownCleanup) || directory.closes != 1 || files.closed || !files.closeAttempted {
		t.Fatal("a lost file close confirmed", err)
	}
}

func TestCleanupCallbackErrorRequiresNoAdditionalOwnerFailure(t *testing.T) {
	native := errors.New("native refusal")
	owner := errors.New("owner close failed")
	if !onlyCallbackError(errors.Join(errors.Join(native, nil), nil), native) {
		t.Fatal("native refusal lost")
	}
	if onlyCallbackError(errors.Join(native, owner), native) || onlyCallbackError(owner, native) {
		t.Fatal("owner failure disguised as native refusal")
	}
}
