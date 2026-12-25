// Package continuity_test ends a process after each write and each effect of a
// compaction, over the real context store, and finishes it in another.
package continuity_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	chat "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	store "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
)

const (
	rootName  = "FAROL_CONTINUITY_ROOT"
	crashName = "FAROL_CONTINUITY_CRASH"
	wayName   = "FAROL_CONTINUITY_WAY"
	endName   = "FAROL_CONTINUITY_END"
	caseName  = "FAROL_CONTINUITY_CASE"
	crashed   = 7
)

var ctx = context.Background()

// product is one process of the product: the store, the provider and the codec,
// ending itself after the boundary it was told to.
type product struct {
	*store.Store
	t         *testing.T
	root      string
	remaining int
}

// passed counts a write or an effect that has happened.
func (p *product) passed() {
	if p.remaining--; p.remaining == 0 {
		os.Exit(crashed)
	}
}

func (p *product) Save(ctx context.Context, next session.Session, grant *session.Grant) error {
	defer p.passed()
	return p.Store.Save(ctx, next, grant)
}

func (p *product) Admit(ctx context.Context, b session.Binding, epoch int64, r session.Request) (session.Admitted, error) {
	defer p.passed()
	return p.Store.Admit(ctx, b, epoch, r)
}

func (p *product) Release(ctx context.Context, grant session.Grant) error {
	defer p.passed()
	return p.Store.Release(ctx, grant)
}

func (p *product) PutCheckpoint(ctx context.Context, c session.Envelope) error {
	defer p.passed()
	return p.Store.PutCheckpoint(ctx, c)
}

func (p *product) PutSource(ctx context.Context, o session.Original) error {
	defer p.passed()
	return p.Store.PutSource(ctx, o)
}

func (p *product) DeleteSource(ctx context.Context, b session.Binding, operation string) error {
	defer p.passed()
	return p.Store.DeleteSource(ctx, b, operation)
}

// The provider keeps what it was asked beside the state, as a remote one would
// remember it.
func (p *product) log() string { return filepath.Join(p.root, "provider.log") }

func (p *product) effects() []string {
	data, err := os.ReadFile(p.log())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		p.t.Fatal(err)
	}
	return strings.Fields(string(data))
}

func (p *product) effect(name string) {
	file, err := os.OpenFile(p.log(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = file.WriteString(name + "\n")
		file.Close()
	}
	if err != nil {
		p.t.Fatal(err)
	}
	p.passed()
}

func (p *product) Select(context.Context, session.Binding, session.Variant, []any) (session.Source, error) {
	return session.RetainedAgent, nil
}

func summary() session.SummaryReceipt {
	return session.SummaryReceipt{
		Outcome: session.ReceiptCompleted, ProviderOperationID: "provider-1", SourceCursor: "cursor-1",
		Content: session.Content{Goal: "invented goal", NextSafeStep: "continue"}.Value(),
	}
}

func (p *product) Request(context.Context, session.SummaryAsk, session.Original) (session.SummaryReceipt, error) {
	p.effect("request")
	return summary(), nil
}

func (p *product) Observe(context.Context, session.SummaryAsk, session.Original) (session.SummaryReceipt, error) {
	if !slices.Contains(p.effects(), "request") {
		return session.SummaryReceipt{Outcome: session.ReceiptNotSubmitted}, nil
	}
	return summary(), nil
}

// Known is what this provider knows without being asked: that nothing was.
func (p *product) Known(ctx context.Context, ask session.SummaryAsk, original session.Original) (session.SummaryReceipt, bool, error) {
	if slices.Contains(p.effects(), "request") {
		return session.SummaryReceipt{}, false, nil
	}
	receipt, err := p.Observe(ctx, ask, original)
	return receipt, true, err
}

func (p *product) Conclude(context.Context, session.SummaryAsk) error { return nil }

func (p *product) Retire(context.Context, session.RetirementAsk, session.Original) (session.Receipt, error) {
	p.effect("retire")
	return session.Receipt{Outcome: session.ReceiptRetired}, nil
}

func (p *product) Build(session.HostCompaction, session.Envelope, session.HandoffLimits) (any, string, error) {
	p.passed()
	return "replacement", "", nil
}

func (p *product) Now() time.Time { return time.UnixMilli(1_790_000_000_000) }

type names struct{}

func (names) Checkpoint() (string, error) { return "checkpoint-1", nil }

func open(t *testing.T, root string, remaining int) (*product, *chat.Continuity) {
	t.Helper()
	opened, err := store.New(filepath.Join(root, "context"), store.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	p := &product{Store: opened, t: t, root: root, remaining: remaining}
	c, err := chat.NewContinuity(chat.ContinuityDependencies{
		Owner: "owner-1", Profile: "profile-1", Store: p, Engine: p, Codec: p, Clock: p, IDs: names{}, Gate: &sync.Mutex{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p, c
}

var compaction = session.HostCompaction{
	Variant: session.CompactionItem, ThreadID: "thread-1", TurnID: "turn-1", ModelID: "chatgpt-web/model-1",
	SourceBoundary: "message-1", History: []any{session.Object{{Name: "text", Value: "invented history"}}},
}

var binding = session.Binding{
	OwnerID: "owner-1", TaskID: "thread-1", HostThreadID: "thread-1", SessionID: "thread-1",
	ProviderProfileID: "profile-1", ModelID: "chatgpt-web/model-1", Mode: "model-1",
}

// finish takes the compaction to its end as the host does: it asks for the
// replacement, then either tells that it took it or sends a turn carrying the
// marker, then sends a turn without one. A summary that never left is asked for
// by the next request.
func finish(t *testing.T, p *product, c *chat.Continuity, way string) {
	t.Helper()
	_, err := c.Replace(ctx, chat.ReplaceCommand{Compaction: compaction})
	if errors.Is(err, chat.CheckpointNotFound) {
		_, err = c.Replace(ctx, chat.ReplaceCommand{Compaction: compaction})
	}
	if err != nil {
		t.Fatalf("replace: %v after %v", err, p.effects())
	}
	// The host has the replacement.
	p.passed()
	if way == "confirm" {
		item := "item-1"
		_, err = c.Confirm(ctx, chat.ConfirmCommand{
			ThreadID: "thread-1", TurnID: "turn-1", ModelID: binding.ModelID, ItemID: &item, Signal: chat.TurnCompleted,
		})
		if err != nil {
			t.Fatalf("confirm: %v", err)
		}
		next(t, c)
		return
	}
	marked(t, p, c)
}

// marked sends the turn carrying the marker, then one without it.
func marked(t *testing.T, p *product, c *chat.Continuity) {
	t.Helper()
	checkpoint, found, err := p.Store.Checkpoint(ctx, binding, "checkpoint-1")
	if err != nil || !found {
		t.Fatal(found, err)
	}
	_, err = c.Prepare(ctx, chat.PrepareCommand{
		ThreadID: "thread-1", TurnID: "turn-2", ModelID: binding.ModelID,
		Replay: session.Replay{Origin: session.CompactionItem, Checkpoint: checkpoint},
	})
	if err != nil {
		t.Fatalf("marker: %v", err)
	}
	next(t, c)
}

// offered reports whether the host may hold the replacement: only then can a
// restarted product be sent its marker.
func offered(t *testing.T, p *product) bool {
	t.Helper()
	current, found, err := p.Store.Load(ctx, binding)
	if err != nil {
		t.Fatal(err)
	}
	switch current.Phase {
	case session.HandoffOffered, session.HostContextConfirmed, session.OldEpochRetired:
		return true
	}
	return found && current.Epoch == 2
}

// next requires a turn without a marker to carry the new context.
func next(t *testing.T, c *chat.Continuity) {
	t.Helper()
	prepared, err := c.Prepare(ctx, chat.PrepareCommand{
		ThreadID: "thread-1", TurnID: "turn-3", ModelID: binding.ModelID,
		Replay: session.Replay{Code: string(chat.CheckpointNotFound)},
	})
	if err != nil || prepared.Context == nil {
		t.Fatalf("after: %+v %v", prepared, err)
	}
}

// finished requires one epoch, one summary and nothing that stops the next
// compaction.
func finished(t *testing.T, p *product, c *chat.Continuity) {
	t.Helper()
	current, found, err := p.Store.Load(ctx, binding)
	if err != nil || !found || current.Phase != session.Active || current.Epoch != 2 {
		t.Errorf("session %v %s %d %v", found, current.Phase, current.Epoch, err)
	}
	if current.LastCompletedRequest == nil {
		t.Fatal("nothing completed")
	}
	// A process that ended after the epoch began may have kept the original,
	// and a turn carrying the marker does not remove it, as in TypeScript: the
	// host's confirmation does.
	item := "item-1"
	if _, err := c.Confirm(ctx, chat.ConfirmCommand{
		ThreadID: "thread-1", TurnID: "turn-1", ModelID: binding.ModelID, ItemID: &item, Signal: chat.TurnCompleted,
	}); err != nil {
		t.Error(err)
	}
	if _, kept, err := p.Source(ctx, binding, current.LastCompletedRequest.OperationID); kept || err != nil {
		t.Error("source", kept, err)
	}
	sent := 0
	for _, effect := range p.effects() {
		if effect == "request" {
			sent++
		}
	}
	if sent != 1 {
		t.Errorf("summary sent %d times: %v", sent, p.effects())
	}
	// A process that ended before it gave the lease back leaves it: the next
	// compaction takes it over.
	next := session.Request{OperationID: "operation-next", Source: session.RetainedAgent, SourceBoundary: "message-next"}
	admitted, err := p.Store.Admit(ctx, binding, 2, next)
	if err != nil || admitted.Grant == nil {
		t.Fatalf("next: %+v %v", admitted, err)
	}
	if err := p.Store.Release(ctx, *admitted.Grant); err != nil {
		t.Error(err)
	}
}

// chatgpt is the desktop side of the summary turns: its page and its fence,
// both kept beside the state so that they outlast a process. end ends one after
// the boundary named.
type chatgpt struct {
	*product
	output, end string
	// elsewhere is the conversation the page moves to while the route gets
	// ready for the send.
	elsewhere string
}

const conversation = "https://chatgpt.com/c/one"

func (c *chatgpt) Save(ctx context.Context, next session.Session, grant *session.Grant) error {
	err := c.Store.Save(ctx, next, grant)
	if err == nil && c.end == "blocked" && next.Phase == session.Blocked {
		os.Exit(crashed)
	}
	return err
}

func (c *chatgpt) DeleteAttempt(ctx context.Context, b session.Binding, operation string) error {
	err := c.Store.DeleteAttempt(ctx, b, operation)
	if err == nil && c.end == "deleted" {
		os.Exit(crashed)
	}
	return err
}

func (c *chatgpt) Check(context.Context, session.Original) (string, error) { return "", nil }

func (c *chatgpt) Open(context.Context, client.PageRef) (client.PageView, bool, error) {
	return client.PageView{Current: conversation, Retained: conversation}, true, nil
}

// shown is what the page notes of itself.
func (c *chatgpt) shown() string {
	switch c.elsewhere {
	case "":
		return conversation
	case "none":
		return ""
	}
	return c.elsewhere
}

func (c *chatgpt) answer() (client.PageAnswer, error) {
	return client.PageAnswer{
		State: client.PageCompleted, Output: c.output,
		Turn: client.PageTurn{UserID: "user-1", AssistantID: "assistant-1", URL: conversation},
	}, nil
}

func (c *chatgpt) Send(_ context.Context, _ client.PageRef, _ session.Original, note func(client.PageTurn) error) (client.PageAnswer, error) {
	if err := note(client.PageTurn{URL: c.shown()}); err != nil {
		return client.PageAnswer{}, err
	}
	c.effect("send")
	return c.answer()
}

func (c *chatgpt) Observe(context.Context, client.PageRef, session.Original, client.PageTurn) (client.PageAnswer, error) {
	return c.answer()
}

func (c *chatgpt) Reset(context.Context, client.PageRef) (bool, error) { return true, nil }
func (c *chatgpt) Dispose(context.Context, client.PageRef) error       { return nil }

// fences is the connector's side of the same desktop: a file for each fence.
type fences struct{ *chatgpt }

func (c *chatgpt) fence(operation string) string { return filepath.Join(c.root, "fence-"+operation) }

func (c *chatgpt) Raise(_ context.Context, operation, _ string) error {
	return os.WriteFile(c.fence(operation), nil, 0o600)
}

func (c *chatgpt) Lower(_ context.Context, operation string) error {
	if err := os.Remove(c.fence(operation)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (c *chatgpt) raised() []string {
	names, err := filepath.Glob(c.fence("*"))
	if err != nil {
		c.t.Fatal(err)
	}
	return names
}

func (c fences) Reconcile(ctx context.Context, open []client.FencedSummary) error {
	for _, name := range c.raised() {
		if err := os.Remove(name); err != nil {
			return err
		}
	}
	for _, summary := range open {
		if err := c.Raise(ctx, summary.OperationID, summary.TaskID); err != nil {
			return err
		}
	}
	return nil
}

func (c fences) Release(context.Context, string) error { return nil }

// unusable are completed outputs that give no checkpoint: no JSON, more than a
// checkpoint holds, and a claim the host's record cannot carry over.
func unusable() map[string][2]string {
	encoded := func(content session.Content) string { return string(session.Encode(content.Value())) }
	unproven := session.Content{Goal: "invented goal", NextSafeStep: "continue", CompletedWork: []session.Evidence{
		{Description: strings.Repeat("d", 4096), EvidenceRefs: []string{"receipt-never-issued"}},
	}}
	return map[string][2]string{
		"malformed": {"not json", "CHECKPOINT_CONTENT_INVALID"},
		"oversized": {encoded(session.Content{Goal: strings.Repeat("g", 300*1024), NextSafeStep: "continue"}), "CHECKPOINT_CONTENT_OVERSIZED"},
		"rejected":  {encoded(unproven), "CHECKPOINT_QUESTIONS_OVERFLOW"},
	}
}

func openChat(t *testing.T, root, output, end string) (*chatgpt, *chat.Continuity) {
	t.Helper()
	p, _ := open(t, root, 0)
	c := &chatgpt{product: p, output: output, end: end}
	turns := chat.NewSummaryTurns(chat.SummaryDependencies{Traces: c, Checkpoints: c, Pages: c, Fence: c, Gate: &sync.Mutex{}})
	continuity, err := chat.NewContinuity(chat.ContinuityDependencies{
		Owner: "owner-1", Profile: "profile-1", Store: c, Tasks: p.Store, Fences: fences{c}, Engine: turns, Codec: p, Clock: p,
		IDs: names{}, Gate: &sync.Mutex{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, continuity
}

// A completed turn that gave nothing usable is over once its blocked result is
// stored: wherever the process ends after that, the next start drops the
// attempt and the fence, and nothing is ever sent again.
func TestARestartFinishesAnUnusableSummary(t *testing.T) {
	restore := chat.RestoreCommand{Tasks: []string{"thread-1"}, Loaded: true, ModelID: binding.ModelID}
	for name, output := range unusable() {
		for _, end := range []string{"blocked", "deleted", ""} {
			t.Run(name+" "+end, func(t *testing.T) {
				root := t.TempDir()
				if err := os.Chmod(root, 0o700); err != nil {
					t.Fatal(err)
				}
				if end != "" {
					child := exec.Command(os.Args[0], "-test.run=^TestCrashing$", "-test.count=1")
					child.Env = append(os.Environ(), rootName+"="+root, endName+"="+end, caseName+"="+name)
					out, err := child.CombinedOutput()
					var exit *exec.ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != crashed {
						t.Fatalf("%v\n%s", err, out)
					}
				} else {
					_, c := openChat(t, root, output[0], "")
					if _, err := c.Replace(ctx, chat.ReplaceCommand{Compaction: compaction}); !errors.Is(err, chat.SummaryBlocked) {
						t.Fatal(err)
					}
				}
				p, c := openChat(t, root, output[0], "")
				restored, err := c.Restore(ctx, restore)
				if err != nil || restored.Fence.Status != chat.FenceReconciled || restored.Fence.Unresolved != 0 {
					t.Fatal(restored, err)
				}
				current, _, err := p.Store.Load(ctx, binding)
				if err != nil || current.Phase != session.Blocked || current.BlockedCode == nil || *current.BlockedCode != output[1] {
					t.Fatal(current.Phase, current.BlockedCode, err)
				}
				attempts, err := p.Store.Attempts(ctx, binding)
				if err != nil || len(attempts) != 0 || len(p.raised()) != 0 {
					t.Fatal(attempts, p.raised(), err)
				}
				if _, err := c.Replace(ctx, chat.ReplaceCommand{Compaction: compaction}); !errors.Is(err, chat.SummaryBlocked) {
					t.Fatal(err)
				}
				if sent := p.effects(); len(sent) != 1 {
					t.Fatal("sent again", sent)
				}
			})
		}
	}
}

// A page that moved to another conversation while the route got ready is
// refused its note: nothing is sent, nothing of the send is stored, and the
// compaction can be asked again.
func TestAPageThatMovedIsRefusedItsSend(t *testing.T) {
	for name, moved := range map[string]string{"to another conversation": conversation + "-b", "to none": "none"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Chmod(root, 0o700); err != nil {
				t.Fatal(err)
			}
			p, c := openChat(t, root, "not json", "")
			p.elsewhere = moved
			if _, err := c.Replace(ctx, chat.ReplaceCommand{Compaction: compaction}); !errors.Is(err, chat.CheckpointNotFound) {
				t.Fatal(err)
			}
			current, _, err := p.Store.Load(ctx, binding)
			if err != nil || current.Phase != session.Active {
				t.Fatal(current.Phase, err)
			}
			attempts, err := p.Store.Attempts(ctx, binding)
			if err != nil || len(attempts) != 0 || len(p.raised()) != 0 || len(p.effects()) != 0 {
				t.Fatal(attempts, p.raised(), p.effects(), err)
			}
		})
	}
}

// Crashing is not a test: the run below starts it to end part way.
func TestCrashing(t *testing.T) {
	root := os.Getenv(rootName)
	if root == "" {
		t.Skip("run by TestARestartAfterAnyStepFinishesWithOneSummary")
	}
	if end := os.Getenv(endName); end != "" {
		_, c := openChat(t, root, unusable()[os.Getenv(caseName)][0], end)
		_, err := c.Replace(ctx, chat.ReplaceCommand{Compaction: compaction})
		t.Fatal("did not end", err)
	}
	remaining, err := strconv.Atoi(os.Getenv(crashName))
	if err != nil {
		t.Fatal(err)
	}
	p, c := open(t, root, remaining)
	finish(t, p, c, os.Getenv(wayName))
}

func TestARestartAfterAnyStepFinishesWithOneSummary(t *testing.T) {
	// The direct way is the marker way, except that the restarted product is
	// sent the marker at once, never asked for the replacement again, from the
	// first step after which the host can hold it.
	for _, way := range []string{"confirm", "marker", "direct"} {
		t.Run(way, func(t *testing.T) {
			steps, direct := 0, 0
			for n := 1; ; n++ {
				root := t.TempDir()
				if err := os.Chmod(root, 0o700); err != nil {
					t.Fatal(err)
				}
				child := exec.Command(os.Args[0], "-test.run=^TestCrashing$", "-test.count=1")
				child.Env = append(os.Environ(), rootName+"="+root, crashName+"="+strconv.Itoa(n), wayName+"="+way)
				out, err := child.CombinedOutput()
				var exit *exec.ExitError
				if err == nil {
					p, c := open(t, root, 0)
					finished(t, p, c)
					break
				}
				if !errors.As(err, &exit) || exit.ExitCode() != crashed {
					t.Fatalf("step %d: %v\n%s", n, err, out)
				}
				p, c := open(t, root, 0)
				if way == "direct" && offered(t, p) {
					direct++
					marked(t, p, c)
				} else {
					finish(t, p, c, way)
				}
				finished(t, p, c)
				if t.Failed() {
					t.Fatalf("after step %d", n)
				}
				steps = n
			}
			// Every write and effect of one compaction.
			t.Logf("%d steps", steps)
			if steps < 15 {
				t.Errorf("only %d steps", steps)
			}
			if way == "direct" && direct < 6 {
				t.Errorf("only %d restarts straight into the turn", direct)
			}
		})
	}
}
