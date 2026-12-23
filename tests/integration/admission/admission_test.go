// Package admission_test holds the Go context store against the TypeScript one,
// run by Node from its source, over one state directory.
package admission_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/domain/session"
	store "github.com/legrch/farol/modules/chat/infra/repos/session"
)

const holderRoot = "FAROL_ADMISSION_HOLDER_ROOT"

var (
	ctx     = context.Background()
	binding = session.Binding{
		OwnerID: "owner-1", TaskID: `<task>&"1"\ ` + "\u00e9\u2028\U0001f600", HostThreadID: "thread-1",
		SessionID: "session-1", ProviderProfileID: "profile-1", ModelID: "model-1", Mode: "standard",
	}
	request = session.Request{OperationID: "operation-1", Source: session.CanonicalHistory, SourceBoundary: "boundary-1"}
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// node finds a Node that runs the TypeScript sources, or says why this test
// cannot run.
func node(t *testing.T) string {
	t.Helper()
	found, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node on PATH to run src/modules/chat/infra/repo/context.ts")
	}
	version, err := exec.Command(found, "-p", "process.versions.node").Output()
	major, _, _ := strings.Cut(strings.TrimSpace(string(version)), ".")
	if number, parsed := strconv.Atoi(major); err != nil || parsed != nil || number < 24 {
		t.Skipf("src/modules/chat/infra/repo/context.ts needs Node 24, found %q: %v", version, err)
	}
	return found
}

// peer is the TypeScript store in its own process.
type peer struct {
	t       *testing.T
	command *exec.Cmd
	input   io.WriteCloser
	output  *bufio.Reader
	errors  strings.Builder
}

// start runs a peer that ends when the test does, or after a few minutes when it
// hangs, which fails the read that waits for it.
func start(t *testing.T, root string) *peer {
	t.Helper()
	limited, cancel := context.WithTimeout(ctx, 5*time.Minute)
	p := &peer{t: t, command: exec.CommandContext(limited, node(t),
		"--experimental-transform-types", "--no-warnings", "peer.mjs", root)}
	p.command.Stderr = &p.errors
	input, err := p.command.StdinPipe()
	check(t, err)
	output, err := p.command.StdoutPipe()
	check(t, err)
	p.input, p.output = input, bufio.NewReader(output)
	check(t, p.command.Start())
	t.Cleanup(func() {
		p.input.Close()
		p.command.Wait()
		cancel()
	})
	return p
}

// call sends one call and returns the answered value, or the error's message.
func (p *peer) call(method string, parameters ...any) (any, string) {
	p.t.Helper()
	line := session.Encode(append([]any{method}, parameters...))
	if _, err := fmt.Fprintf(p.input, "%s\n", line); err != nil {
		p.t.Fatal(err)
	}
	answer, err := p.output.ReadBytes('\n')
	if err != nil {
		p.command.Wait()
		p.t.Fatalf("%s: no answer: %v\n%s", method, err, p.errors.String())
	}
	value, ok := session.Parse(answer)
	object, isObject := value.(session.Object)
	if !ok || !isObject || len(object) != 1 {
		p.t.Fatalf("%s: %s", method, answer)
	}
	if object[0].Name == "error" {
		message, _ := object[0].Value.(string)
		return nil, message
	}
	return object[0].Value, ""
}

// do is a call that must succeed.
func (p *peer) do(method string, parameters ...any) any {
	p.t.Helper()
	value, failed := p.call(method, parameters...)
	if failed != "" {
		p.t.Fatalf("%s: %s", method, failed)
	}
	return value
}

// same requires the TypeScript store to read what was written.
func (p *peer) same(want session.Object, method string, parameters ...any) {
	p.t.Helper()
	if got := p.do(method, parameters...); string(session.Encode(got)) != string(session.Encode(want)) {
		p.t.Errorf("%s: %s want %s", method, session.Encode(got), session.Encode(want))
	}
}

func open(t *testing.T, root string) *store.Store {
	t.Helper()
	s, err := store.New(root, store.Defaults())
	check(t, err)
	return s
}

func private(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	check(t, os.Chmod(root, 0o700))
	return root
}

// acquire has TypeScript take the lease and returns the lease it was given.
func (p *peer) acquire() any {
	p.t.Helper()
	answer, _ := p.do("acquireCompactionAdmission", binding.Value(), 1.0, request.Value()).(session.Object)
	for _, member := range answer {
		if member.Name == "lease" {
			return member.Value
		}
	}
	p.t.Fatalf("not admitted: %s", session.Encode(answer))
	return nil
}

func admit(t *testing.T, s *store.Store) session.Grant {
	t.Helper()
	got, err := s.Admit(ctx, binding, 1, request)
	check(t, err)
	if got.Grant == nil {
		t.Fatalf("not admitted: %+v", got)
	}
	return *got.Grant
}

func ambiguous(t *testing.T, s *store.Store, p *peer) {
	t.Helper()
	const code = "CONTEXT_ADMISSION_OWNER_AMBIGUOUS"
	if s != nil {
		if _, err := s.Admit(ctx, binding, 1, request); err == nil || err.Error() != code {
			t.Errorf("Go beside a live holder: %v", err)
		}
		return
	}
	if _, failed := p.call("acquireCompactionAdmission", binding.Value(), 1.0, request.Value()); failed != code {
		t.Errorf("TypeScript beside a live holder: %q", failed)
	}
}

func TestEachExcludesTheOtherWhileItLives(t *testing.T) {
	root := private(t)
	s, p := open(t, root), start(t, root)
	grant := admit(t, s)
	ambiguous(t, nil, p)
	check(t, s.Release(ctx, grant))
	lease := p.acquire()
	ambiguous(t, s, nil)
	p.do("releaseCompactionAdmission", lease)
	check(t, s.Release(ctx, admit(t, s)))
}

// Holder is not a test: the run below starts it to take the lease and end
// without giving it back.
func TestHolder(t *testing.T) {
	root := os.Getenv(holderRoot)
	if root == "" {
		t.Skip("run by TestEachRepairsTheLeaseOfADeadHolder")
	}
	admit(t, open(t, root))
}

func TestEachRepairsTheLeaseOfADeadHolder(t *testing.T) {
	root := private(t)
	dead := start(t, root)
	dead.acquire()
	ambiguous(t, open(t, root), nil)
	check(t, dead.command.Process.Kill())
	dead.command.Wait()
	s := open(t, root)
	check(t, s.Release(ctx, admit(t, s)))

	holder := exec.Command(os.Args[0], "-test.run=^TestHolder$", "-test.count=1")
	holder.Env = append(os.Environ(), holderRoot+"="+root)
	if out, err := holder.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	p := start(t, root)
	p.do("releaseCompactionAdmission", p.acquire())
}

// writer is one side of a whole compaction.
type writer interface {
	admit()
	save(session.Session)
	source(session.Original)
	publish(store.Publication)
	release()
}

type goWriter struct {
	t     *testing.T
	s     *store.Store
	grant session.Grant
}

func (w *goWriter) admit() { w.grant = admit(w.t, w.s) }
func (w *goWriter) save(s session.Session) {
	w.t.Helper()
	check(w.t, w.s.Save(ctx, s, &w.grant))
}
func (w *goWriter) source(original session.Original) { check(w.t, w.s.PutSource(ctx, original)) }
func (w *goWriter) publish(publication store.Publication) {
	got, err := w.s.Publish(ctx, publication, w.grant)
	check(w.t, err)
	if got.Standing != store.Published {
		w.t.Error(got.Standing)
	}
}
func (w *goWriter) release() { check(w.t, w.s.Release(ctx, w.grant)) }

type nodeWriter struct {
	p     *peer
	lease any
}

func (w *nodeWriter) admit()                 { w.lease = w.p.acquire() }
func (w *nodeWriter) save(s session.Session) { w.p.do("save", s.Value(), w.lease) }
func (w *nodeWriter) source(original session.Original) {
	w.p.do("putSource", sourceValue(w.p.t, original))
}
func (w *nodeWriter) publish(publication store.Publication) {
	w.p.do("publishCheckpoint", publication.Value(), w.lease)
}
func (w *nodeWriter) release() { w.p.do("releaseCompactionAdmission", w.lease) }

// sourceValue is the source as its record spells it.
func sourceValue(t *testing.T, original session.Original) session.Object {
	t.Helper()
	data, err := store.EncodeOriginal(original)
	check(t, err)
	record, _ := session.Parse(data)
	object := record.(session.Object)
	return object[len(object)-1].Value.(session.Object)
}

type compaction struct {
	completed session.Session
	envelope  session.Envelope
	source    session.Original
	published store.Publication
}

// compact drives one whole compaction through w.
func compact(t *testing.T, w writer) compaction {
	t.Helper()
	source := session.Original{
		OperationID: request.OperationID, Binding: binding, Source: request.Source,
		SourceBoundary: request.SourceBoundary, Variant: session.CompactionItem,
		History: []any{session.Object{{Name: "text", Value: "invented \xed\xa0\x80 history\n"}}, 1e21, -0.5},
	}
	current := session.New(binding)
	step := func(next session.Session, err error) {
		t.Helper()
		check(t, err)
		current = next
		w.save(current)
	}
	w.admit()
	w.source(source)
	step(current.BeginCompaction(request))
	step(current.RequestCheckpoint())
	step(current.MarkSummaryDispatchObserved())
	envelope, err := session.NewEnvelope(current, session.Content{Goal: "invented goal", NextSafeStep: "continue"},
		session.Metadata{CheckpointID: "checkpoint-1", ProviderOperationID: "provider-1", SourceCursor: "cursor-1", CreatedAt: 1_790_000_000_000.5})
	check(t, err)
	envelope, err = session.ValidateEnvelope(envelope.Value(), store.Defaults().Content)
	check(t, err)
	step(current.RecordValidatedCheckpoint(envelope.Identity()))
	published := store.Publication{Checkpoint: envelope, Expected: store.Expected{
		Source: source, SourceSHA256: store.SourceDigest(source), SourceEpoch: 1, Policy: store.Defaults().Policy(),
	}}
	w.publish(published)
	step(current.MarkCheckpointStored())
	step(current.OfferCheckpointHandoff())
	step(current.ConfirmHostContext("host-1"))
	step(current.MarkOldEpochRetired())
	step(current.ActivateNextEpoch())
	w.release()
	return compaction{current, envelope, source, published}
}

func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	check(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		text := ""
		if !entry.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			text = string(data)
		}
		name, err := filepath.Rel(root, path)
		out[name] = fmt.Sprintf("%v %s", info.Mode(), text)
		return err
	}))
	return out
}

// The same calls leave the same tree, and each reads and settles the other's.
func TestBothWriteTheSameTreeAndReadEachOthers(t *testing.T) {
	ofGo, ofNode := private(t), private(t)
	written := compact(t, &goWriter{t: t, s: open(t, ofGo)})
	compact(t, &nodeWriter{p: start(t, ofNode)})
	if !maps.Equal(tree(t, ofGo), tree(t, ofNode)) {
		t.Errorf("Go wrote %v\nTypeScript wrote %v", tree(t, ofGo), tree(t, ofNode))
	}

	// TypeScript over the tree Go wrote.
	p := start(t, ofGo)
	p.same(written.completed.Value(), "load", binding.Value())
	p.same(written.envelope.Value(), "get", binding.Value(), "checkpoint-1")
	p.same(sourceValue(t, written.source), "getSource", binding.Value(), request.OperationID)
	observed := p.do("observeCheckpoint", binding.Value(), request.OperationID)
	if !strings.HasPrefix(string(session.Encode(observed)), `{"status":"published",`) {
		t.Errorf("%s", session.Encode(observed))
	}
	p.do("deleteSource", binding.Value(), request.OperationID)
	p.do("deleteTask", binding.Value())
	if got := p.do("load", binding.Value()); got != nil {
		t.Errorf("still there: %s", session.Encode(got))
	}

	// Go over the tree TypeScript wrote.
	s := open(t, ofNode)
	loaded, found, err := s.Load(ctx, binding)
	check(t, err)
	if !found || string(session.Encode(loaded.Value())) != string(session.Encode(written.completed.Value())) {
		t.Errorf("session %s", session.Encode(loaded.Value()))
	}
	standing, err := s.Observe(ctx, binding, request.OperationID)
	check(t, err)
	if standing.Standing != store.Published || standing.SHA256 == "" {
		t.Errorf("%+v", standing)
	}
	repeated, err := s.Publish(ctx, written.published, session.Grant{})
	check(t, err)
	if repeated.Standing != store.Published {
		t.Error(repeated.Standing)
	}
	listed, err := s.Tasks(ctx)
	check(t, err)
	if len(listed) != 1 || !listed[0].Readable || listed[0].Binding != binding {
		t.Errorf("%+v", listed)
	}
	check(t, s.DeleteSource(ctx, binding, request.OperationID))
	check(t, s.DeleteTask(ctx, binding))
}
