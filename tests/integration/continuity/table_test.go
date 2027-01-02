//go:build darwin || linux

package continuity_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	continuitycap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/continuity"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	sessionrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
	"github.com/legrch/farol/tests/support/retained"
)

// The table of the reference page: what a start and the close of its task make
// of a compaction, by where an earlier version left it.

// left is one way a compaction is left.
type left struct {
	name  string
	phase session.Phase
	// observed: the page was seen to answer.
	observed bool
	// code is what a blocked compaction, or one of unknown outcome, stopped for.
	code string
	// attempt is how far the record of the send came; summary, that its result
	// is kept.
	attempt session.Progress
	summary bool
	// started is the phase a start leaves.
	started session.Phase
	// retained: a summary that may still be running, or one that gave nothing,
	// keeps its context when the task is closed.
	retained bool
	// unresolved counts the fences a start leaves up.
	unresolved int
}

var table = []left{
	{name: "quiescing", phase: session.Quiescing, started: session.Active},
	{name: "requested, nothing asked", phase: session.CheckpointRequested, started: session.Active},
	{
		name:    "requested, send only prepared",
		phase:   session.CheckpointRequested,
		attempt: session.Prepared,
		started: session.Active,
	},
	{name: "requested, summary kept", phase: session.CheckpointRequested, summary: true, started: session.DurablyStored},
	{
		name:     "observed, summary kept",
		phase:    session.CheckpointRequested,
		observed: true,
		summary:  true,
		started:  session.DurablyStored,
	},
	{
		name:    "requested, summary and its send kept",
		phase:   session.CheckpointRequested,
		attempt: session.PossibleSend,
		summary: true,
		started: session.DurablyStored,
	},
	{name: "validated", phase: session.Validated, started: session.Validated},
	{name: "durably stored", phase: session.DurablyStored, started: session.DurablyStored},
	{name: "offered", phase: session.HandoffOffered, started: session.HandoffOffered},
	{
		name:    "offered, send kept",
		phase:   session.HandoffOffered,
		attempt: session.PossibleSend,
		summary: true,
		started: session.HandoffOffered,
	},
	{name: "confirmed", phase: session.HostContextConfirmed, started: session.HostContextConfirmed},
	{
		name:    "retirement failed",
		phase:   session.OutcomeUnknown,
		code:    "SOURCE_RETIREMENT_UNKNOWN",
		started: session.OutcomeUnknown,
	},
	{name: "retired", phase: session.OldEpochRetired, started: session.OldEpochRetired},
	{
		name:     "gave nothing usable",
		phase:    session.Blocked,
		observed: true,
		code:     "CHECKPOINT_CONTENT_INVALID",
		attempt:  session.PossibleSend,
		started:  session.Blocked,
		retained: true,
	},
	{
		name:       "may have left",
		phase:      session.CheckpointRequested,
		attempt:    session.PossibleSend,
		started:    session.CheckpointRequested,
		retained:   true,
		unresolved: 1,
	},
	{
		name:       "outcome unknown",
		phase:      session.OutcomeUnknown,
		observed:   true,
		code:       "SUMMARY_OUTCOME_UNKNOWN",
		attempt:    session.PossibleSend,
		started:    session.OutcomeUnknown,
		retained:   true,
		unresolved: 1,
	},
}

// lay writes what an earlier version left: the checkpoint of a first
// compaction, and its second one as the row says.
func lay(t *testing.T, root string, row left) {
	t.Helper()
	s := kept(t, root)
	compact(t, root, s, session.New(binding), 1, left{phase: session.Active})
	currentPtr, err := s.FindSession(ctx, binding)
	var current session.Session
	if currentPtr != nil {
		current = *currentPtr
	}
	if err != nil || current.Phase() != session.Active || current.SourceEpoch() != 2 {
		t.Fatal("the first compaction", current.Phase(), current.SourceEpoch(), err)
	}
	compact(t, root, s, current, 2, row)
	if current, err := s.FindSession(ctx, binding); err != nil || current == nil || current.Phase() != row.phase {
		t.Fatal("the second compaction", current.Phase(), err)
	}
}

// compact stores the steps of one compaction up to the phase of the row, in the
// order the product stored them.
func compact(t *testing.T, root string, s *sessionrepo.Repo, current session.Session, number int, row left) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	request := requested(number)
	lay := func(directory string, data []byte) {
		t.Helper()
		check(retained.Write(sessionrepo.Keyed(directory, request.OperationID), data))
	}
	lay(sessionrepo.Layout{Root: filepath.Join(root, "context")}.Originals(current.Binding()), retained.Original(original(current.Binding(), request)))
	admitted, err := s.AdmitAttempt(ctx, session.Admission{
		Binding:     current.Binding(),
		SourceEpoch: current.SourceEpoch(),
		Request:     request,
	})
	check(err)
	if admitted.Grant == nil {
		t.Fatal("not admitted", admitted.Conflict)
	}
	save := func(next session.Session, err error) {
		t.Helper()
		check(err)
		check(s.SaveSession(ctx, repoport.SaveSessionParams{
			Next:  next,
			Grant: admitted.Grant,
		}))
		current = next
	}
	stop := func() {
		t.Helper()
		switch row.phase {
		case session.Blocked:
			save(current.BlockContext(row.code))
		case session.OutcomeUnknown:
			save(retained.Unknown(current, row.code), nil)
		}
		check(s.ReleaseGrant(ctx, *admitted.Grant))
	}
	provider, cursor := "provider-"+strconv.Itoa(number), "cursor-"+strconv.Itoa(number)
	save(retained.Begun(current, request), nil)
	if row.phase == session.Quiescing {
		stop()
		return
	}
	save(current.RequestCheckpoint())
	if row.attempt != "" {
		lay(sessionrepo.Layout{Root: filepath.Join(root, "context")}.Attempts(current.Binding()), retained.Attempt(session.Attempt{
			OperationID:    request.OperationID,
			Binding:        current.Binding(),
			Source:         request.Source,
			SourceBoundary: request.SourceBoundary,
			Phase:          row.attempt,
		}))
	}
	if row.summary {
		lay(sessionrepo.Layout{Root: filepath.Join(root, "context")}.Summaries(current.Binding()), retained.Summary(session.Summary{
			OperationID:         request.OperationID,
			Binding:             current.Binding(),
			ProviderOperationID: provider,
			SourceCursor:        cursor,
			Content:             summary,
		}))
	}
	finishes := row.code == "SOURCE_RETIREMENT_UNKNOWN"
	if row.phase == session.CheckpointRequested || row.code != "" && !finishes {
		if row.observed {
			save(current.MarkSummaryDispatchObserved())
		}
		stop()
		return
	}
	save(current.MarkSummaryDispatchObserved())
	checkpoint, err := session.NewEnvelope(current, summary, session.Metadata{
		CheckpointID:        "checkpoint-" + strconv.Itoa(number),
		ProviderOperationID: provider,
		ParentCheckpointID:  current.LastCheckpointID(),
		SourceCursor:        cursor,
		CreatedAt:           1_790_000_000_000,
	})
	check(err)
	for _, step := range []struct {
		phase session.Phase
		take  func() (session.Session, error)
	}{
		{session.Validated, func() (session.Session, error) { return current.RecordValidatedCheckpoint(checkpoint.Identity()) }},
		{session.DurablyStored, func() (session.Session, error) {
			check(s.PutCheckpoint(ctx, checkpoint))
			return current.MarkCheckpointStored()
		}},
		{session.HandoffOffered, func() (session.Session, error) { return retained.Offered(current), nil }},
		{session.HostContextConfirmed, func() (session.Session, error) { return retained.Confirmed(current, "host-context"), nil }},
		{session.OldEpochRetired, func() (session.Session, error) { return current.MarkOldEpochRetired() }},
		{session.Active, func() (session.Session, error) { return current.ActivateNextEpoch() }},
	} {
		save(step.take())
		if step.phase == row.phase || finishes && step.phase == session.HostContextConfirmed {
			break
		}
	}
	stop()
}

func requested(number int) session.Request {
	return session.Request{
		OperationID:    "operation-" + strconv.Itoa(number),
		Source:         session.CanonicalHistory,
		SourceBoundary: "message-" + strconv.Itoa(number),
	}
}

func original(binding session.Binding, request session.Request) session.Original {
	return session.Original{
		OperationID:    request.OperationID,
		Binding:        binding,
		Source:         request.Source,
		SourceBoundary: request.SourceBoundary,
		Variant:        session.CompactionItem,
		History: []any{codec.Object{{
			Name:  "text",
			Value: "invented history",
		}}},
	}
}

// started is what a start showed and concluded.
type started struct {
	capabilityport.ContextRecovery
	fence session.Fence
}

func start(t *testing.T, c *continuitycap.Capability, tasks ...string) started {
	t.Helper()
	recovery, err := c.Recover(ctx, capabilityport.RecoverContextParams{
		Tasks:  tasks,
		Loaded: true,
	})
	fence, concluded := c.Concluded()
	if err != nil || !recovery.Restored || !concluded || fence.Status != "reconciled" {
		t.Fatal(recovery, fence, err)
	}
	return started{recovery, fence}
}

func remove(c *continuitycap.Capability) error { return c.Delete(ctx, binding.TaskID) }

// listed says whether the store still holds a context of the task.
func listed(t *testing.T, p *product) bool {
	t.Helper()
	tasks, err := p.ListTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(tasks, func(task session.TaskBinding) bool { return task.Binding.TaskID == binding.TaskID })
}

// ended requires that the context went with its task, or was kept for what may
// still be running in it.
func (row left) ended(t *testing.T, p *product) {
	t.Helper()
	currentPtr, err := p.FindSession(ctx, binding)
	found := currentPtr != nil
	var current session.Session
	if currentPtr != nil {
		current = *currentPtr
	}
	if err != nil || found != row.retained || found && current.Phase() != row.phase {
		t.Fatalf("after the close: found %v %s %v", found, current.Phase(), err)
	}
}

func TestAStartBringsEveryLeftCompactionToWhereItCanStay(t *testing.T) {
	for _, row := range table {
		t.Run(row.name, func(t *testing.T) {
			root := private(t)
			lay(t, root, row)
			// A second start finds nothing more to do.
			for range 2 {
				p, c := begun(t, root, 0)
				row.stands(t, p, start(t, c, binding.TaskID), row.started)
			}
			p, c := begun(t, root, 0)
			if err := remove(c); (err != nil) != row.retained {
				t.Fatal("the close after a start", err)
			}
			row.ended(t, p)
		})
	}
}

// stands requires the phase a start leaves, that it is shown, and the fences and
// the records of a send that belong to it.
func (row left) stands(t *testing.T, p *product, result started, phase session.Phase) {
	t.Helper()
	currentPtr, err := p.FindSession(ctx, binding)
	found := currentPtr != nil
	var current session.Session
	if currentPtr != nil {
		current = *currentPtr
	}
	if err != nil || !found || current.Phase() != phase {
		t.Fatalf("a start left %s %v, want %s", current.Phase(), err, phase)
	}
	if len(result.Shown) != 1 || result.Shown[binding.TaskID].Phase != session.Phase(phase) {
		t.Fatalf("a start shows %+v", result)
	}
	if up := (fences{p}).raised(); result.fence.Unresolved != row.unresolved || len(up) != row.unresolved {
		t.Fatalf("%d fences up, told %d, want %d", len(up), result.fence.Unresolved, row.unresolved)
	}
	if attempts, err := p.ListAttempts(ctx, binding); err != nil || row.unresolved == 0 && phase == session.Blocked && len(attempts) != 0 {
		t.Fatal("the send of a turn that is over is still recorded", attempts, err)
	}
}

func TestTheCloseOfATaskTakesWhatIsLeftOfItsCompaction(t *testing.T) {
	for _, row := range table {
		t.Run(row.name, func(t *testing.T) {
			root := private(t)
			lay(t, root, row)
			p, c := begun(t, root, 0)
			if err := remove(c); (err != nil) != row.retained {
				t.Fatal(err)
			}
			row.ended(t, p)
		})
	}
}

// A task that was closed while nothing ran, or whose close failed, is not among
// the tasks of the next start.
func TestAStartTakesTheContextOfATaskThatIsGone(t *testing.T) {
	for _, row := range table {
		t.Run(row.name, func(t *testing.T) {
			root := private(t)
			lay(t, root, row)
			p, c := begun(t, root, 0)
			result := start(t, c)
			if listed(t, p) != row.retained || result.fence.Unresolved != row.unresolved ||
				len((fences{p}).raised()) != row.unresolved {
				t.Fatalf("%+v", result)
			}
			row.ended(t, p)
		})
	}
}

// A first compaction that ended before its session was stored leaves only its
// admission: nothing was asked, so a start reconciles past it and the close
// takes it.
func TestACompactionWhoseSessionWasNeverStoredBlocksNothing(t *testing.T) {
	root := private(t)
	s, request := kept(t, root), requested(1)
	path := sessionrepo.Keyed(sessionrepo.Layout{Root: filepath.Join(root, "context")}.Originals(binding), request.OperationID)
	if err := retained.Write(path, retained.Original(original(binding, request))); err != nil {
		t.Fatal(err)
	}
	admitted, err := s.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     request,
	})
	if err != nil || admitted.Grant == nil || s.ReleaseGrant(ctx, *admitted.Grant) != nil {
		t.Fatal(admitted, err)
	}
	_, c := begun(t, root, 0)
	if result := start(t, c, binding.TaskID); len(result.Shown) != 0 || result.fence.Unresolved != 0 {
		t.Fatalf("%+v", result)
	}
	if err := remove(c); err != nil {
		t.Fatal(err)
	}
	if tasks, err := kept(t, root).ListTasks(ctx); err != nil || len(tasks) != 0 {
		t.Fatal(tasks, err)
	}
}

const (
	rootName  = "FAROL_CONTINUITY_ROOT"
	crashName = "FAROL_CONTINUITY_CRASH"
	eventName = "FAROL_CONTINUITY_EVENT"
	onStart   = "start"
	onClose   = "close"
)

// Crashing is not a test: the run below starts it to end part way.
func TestCrashing(t *testing.T) {
	root := os.Getenv(rootName)
	if root == "" {
		t.Skip("run by TestAStartOrACloseThatEndsPartWayIsFinishedByTheNextOne")
	}
	remaining, err := strconv.Atoi(os.Getenv(crashName))
	if err != nil {
		t.Fatal(err)
	}
	_, c := begun(t, root, remaining)
	if os.Getenv(eventName) == onStart {
		start(t, c, binding.TaskID)
	} else {
		_ = remove(c)
	}
}

func TestAStartOrACloseThatEndsPartWayIsFinishedByTheNextOne(t *testing.T) {
	for _, row := range table {
		for _, event := range []string{onStart, onClose} {
			t.Run(row.name+"/"+event, func(t *testing.T) {
				t.Parallel()
				for n := 1; ; n++ {
					root := private(t)
					lay(t, root, row)
					child := exec.Command(os.Args[0], "-test.run=^TestCrashing$", "-test.count=1")
					child.Env = append(os.Environ(), rootName+"="+root, crashName+"="+strconv.Itoa(n), eventName+"="+event)
					out, err := child.CombinedOutput()
					if err == nil {
						t.Logf("%d writes", n-1)
						return
					}
					var exit *exec.ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != crashed {
						t.Fatalf("write %d: %v\n%s", n, err, out)
					}
					// The process that ended still holds the lease of the session.
					if event == onStart {
						p, c := begun(t, root, 0)
						result, phase := start(t, c, binding.TaskID), row.started
						// The checkpoint is named before it is written: one
						// that ended between the two stays named.
						currentPtr, _ := p.FindSession(ctx, binding)
						var current session.Session
						if currentPtr != nil {
							current = *currentPtr
						}
						if phase == session.DurablyStored && current.Phase() == session.Validated {
							phase = session.Validated
						}
						row.stands(t, p, result, phase)
					}
					p, c := begun(t, root, 0)
					if err := remove(c); (err != nil) != row.retained {
						t.Fatalf("the close after write %d: %v", n, err)
					}
					row.ended(t, p)
					if up := (fences{p}).raised(); !row.retained && len(up) != 0 {
						t.Fatal("the closed task keeps a fence", up)
					}
				}
			})
		}
	}
}
