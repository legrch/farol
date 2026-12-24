package execution

import (
	"context"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"sync"
	"testing"
)

// These are symbolic policy fixtures. No real parser/admission, filesystem,
// digest, journal durability, lease, process or installed route is qualified.
type parserFixture struct {
	request release.HelperRequest
	err     error
	parse   func(context.Context, []byte)
}

func (p *parserFixture) Parse(ctx context.Context, data []byte) (release.HelperRequest, error) {
	if p.parse != nil {
		p.parse(ctx, data)
	}
	return p.request, p.err
}

type treeFixture struct {
	identity release.HelperIdentity
	build    release.HelperBuild
}

type runtimeFixture struct {
	request release.HelperRequest
	trees   map[client.HelperRecoveryEntry]treeFixture
	phase   string
	trace   []string
	match   bool
	reject  bool
	before  func(string) error
	after   func(string)
}

func requestFixture(action string) release.HelperRequest {
	location := "symbolic-install-location"
	return release.HelperRequest{Action: action, Source: release.HelperBuild{Version: "alpha-1", Digest: "source", BuildID: "source-id"}, Target: release.HelperBuild{Version: "alpha-2", Digest: "target", BuildID: "target-id"}, InstallLocation: &location, LeaseIdentity: &release.HelperIdentity{Device: "1", Inode: "9"}, Predecessor: &release.HelperPredecessor{Kind: "symbolic"}}
}
func newRuntime(request release.HelperRequest) *runtimeFixture {
	r := &runtimeFixture{request: request, trees: make(map[client.HelperRecoveryEntry]treeFixture), match: true}
	source := treeFixture{release.HelperIdentity{Device: "1", Inode: "101"}, request.Source}
	target := treeFixture{release.HelperIdentity{Device: "1", Inode: "202"}, request.Target}
	if request.Action == "rollback" {
		r.trees[client.EntryApp], r.trees[client.EntryPrevious], r.phase = target, source, "verified"
	} else {
		r.trees[client.EntryApp], r.trees[client.EntryStaged] = source, target
	}
	return r
}
func (r *runtimeFixture) call(name string, fn func() error) error {
	r.trace = append(r.trace, name)
	if r.before != nil {
		if err := r.before(name); err != nil {
			return err
		}
	}
	err := fn()
	if r.after != nil {
		r.after(name)
	}
	return err
}
func (r *runtimeFixture) Entries(context.Context) (v client.HelperRecoveryEntries, err error) {
	err = r.call("entries", func() error {
		entries := []*client.HelperRecoveryEntrySnapshot{&v.App, &v.Staged, &v.Previous, &v.Failed}
		for i, out := range entries {
			if tree, ok := r.trees[client.HelperRecoveryEntry(i)]; ok {
				*out = client.HelperRecoveryEntrySnapshot{Present: true, Directory: true, OwnedByEffectiveUser: true, Identity: tree.identity}
			}
		}
		v.RejectedTarget.Present = r.reject
		return nil
	})
	return
}
func (r *runtimeFixture) ReadPhase(context.Context) (string, error) {
	err := r.call("read", func() error { return nil })
	return r.phase, err
}
func (r *runtimeFixture) VerifyTree(_ context.Context, entry client.HelperRecoveryEntry, build release.HelperBuild) error {
	return r.call(fmt.Sprintf("verify:%d:%s", entry, build.Version), func() error {
		if tree, ok := r.trees[entry]; !ok || tree.build != build {
			return &release.HelperRecoveryFailure{Code: "tree", Phase: "refused"}
		}
		return nil
	})
}
func (r *runtimeFixture) MatchesTree(_ context.Context, entry client.HelperRecoveryEntry, build release.HelperBuild) (bool, error) {
	err := r.call("matches", func() error { return nil })
	return r.match && r.trees[entry].build == build, err
}
func (r *runtimeFixture) Fence(context.Context) error {
	return r.call("fence", func() error { return nil })
}
func (r *runtimeFixture) Prepare(context.Context) error {
	return r.call("prepare", func() error {
		if r.phase != "" {
			return &release.HelperRecoveryFailure{Code: "operation_exists", Phase: "refused"}
		}
		r.phase = "prepared"
		return nil
	})
}
func (r *runtimeFixture) WritePhase(_ context.Context, phase string) error {
	return r.call("write:"+phase, func() error { r.phase = phase; return nil })
}
func (r *runtimeFixture) Rename(_ context.Context, from, to client.HelperRecoveryEntry, expected release.HelperIdentity) error {
	return r.call(fmt.Sprintf("rename:%d:%d", from, to), func() error {
		tree, ok := r.trees[from]
		_, collision := r.trees[to]
		if !ok || collision || tree.identity != expected {
			return &release.HelperRecoveryFailure{Code: "rename_identity", Phase: "refused"}
		}
		r.trees[to] = tree
		delete(r.trees, from)
		return nil
	})
}
func (r *runtimeFixture) Exchange(_ context.Context, left, right client.HelperRecoveryEntry, leftID, rightID release.HelperIdentity) error {
	return r.call(fmt.Sprintf("exchange:%d:%d", left, right), func() error {
		l, lok := r.trees[left]
		rightTree, rok := r.trees[right]
		if !lok || !rok || l.identity != leftID || rightTree.identity != rightID {
			return &release.HelperRecoveryFailure{Code: "exchange_identity", Phase: "refused"}
		}
		r.trees[left], r.trees[right] = rightTree, l
		return nil
	})
}
func (r *runtimeFixture) RejectTarget(_ context.Context, expected release.HelperIdentity) error {
	return r.call("reject", func() error {
		if r.reject || r.trees[client.EntryFailed].identity != expected {
			return &release.HelperRecoveryFailure{Code: "target_uncertain", Phase: "refused"}
		}
		r.reject = true
		return nil
	})
}
func bindFixture(t *testing.T, action string) (*Service, *runtimeFixture) {
	t.Helper()
	request := requestFixture(action)
	runtime := newRuntime(request)
	s, err := Bind(context.Background(), []byte("symbolic input"), &parserFixture{request: request}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	return s, runtime
}
func failureFixture(t *testing.T, err error, code, phase string, internal, uncertain bool) *Failure {
	t.Helper()
	f, ok := err.(*Failure)
	if !ok || f == nil || f.Code != code || f.Phase != phase || f.Internal != internal || f.Uncertain != uncertain || err.Error() != "helper_execution_failure" {
		t.Fatalf("failure %#v; want %s/%s internal=%v uncertain=%v", err, code, phase, internal, uncertain)
	}
	return f
}

func TestOneAttemptIncludesCanceledAndConcurrentCopiedServices(t *testing.T) {
	s, r := bindFixture(t, "apply")
	copy := *s
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := s.Apply(ctx, ApplyCommand{})
	if result != nil || len(r.trace) != 0 {
		t.Fatal("canceled attempt reached port")
	}
	failureFixture(t, err, "canceled", "refused", false, false)
	result, err = copy.Apply(context.Background(), ApplyCommand{})
	if result != nil || len(r.trace) != 0 {
		t.Fatal("copy replayed consumed attempt")
	}
	failureFixture(t, err, "execution_attempt_unknown", "refused", false, true)

	s, r = bindFixture(t, "apply")
	copy = *s
	var wg sync.WaitGroup
	results := make(chan error, 16)
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			owner := s
			if i%2 == 1 {
				owner = &copy
			}
			_, err := owner.Apply(context.Background(), ApplyCommand{})
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else {
			failureFixture(t, err, "execution_attempt_unknown", "refused", false, true)
		}
	}
	if successes != 1 || r.phase != "verified" {
		t.Fatal("concurrent attempts did not consume exactly once")
	}
}

func TestBoundRequestDoesNotAliasInputOrParserPointers(t *testing.T) {
	r := requestFixture("apply")
	p := &parserFixture{request: r, parse: func(_ context.Context, raw []byte) { raw[0] = 'x' }}
	runtime := newRuntime(r)
	input := []byte("symbolic")
	s, err := Bind(context.Background(), input, p, runtime)
	if err != nil {
		t.Fatal(err)
	}
	*r.InstallLocation = "changed"
	r.Predecessor.Kind = "changed"
	r.LeaseIdentity.Inode = "changed"
	if string(input) != "symbolic" || *s.request.InstallLocation != "symbolic-install-location" || s.request.Predecessor.Kind != "symbolic" || s.request.LeaseIdentity.Inode != "9" {
		t.Fatal("captured request aliases parser or caller")
	}
}

type cyclicCause struct{}

func (cyclicCause) Error() string   { return "private cyclic cause" }
func (c cyclicCause) Unwrap() error { return c }

func TestPortFailuresPreserveUnknownAndOpaqueClassification(t *testing.T) {
	for _, kind := range []string{"known-before", "known-after", "uncertain-before", "opaque-before", "opaque-join", "malformed", "cyclic"} {
		t.Run(kind, func(t *testing.T) {
			s, r := bindFixture(t, "apply")
			cause := error(&release.HelperRecoveryFailure{Code: "lease_changed", Phase: "refused"})
			at, code, phase, internal, unknown := "prepare", "lease_changed", "refused", false, false
			switch kind {
			case "known-after":
				at, phase, unknown = "exchange:0:1", "prepared", true
			case "uncertain-before":
				cause.(*release.HelperRecoveryFailure).Uncertain = true
				unknown = true
			case "opaque-before":
				cause = errors.New("private native path failure")
				code, internal, unknown = "internal", true, true
			case "opaque-join":
				cause = errors.Join(cause, &release.HelperRecoveryFailure{Code: "effect", Phase: "refused", Uncertain: true})
				at, code, internal, unknown = "entries", "internal", true, true
			case "malformed":
				cause = &release.HelperRecoveryFailure{Code: "private\npath", Phase: "refused"}
				code, internal, unknown = "internal", true, true
			case "cyclic":
				cause = cyclicCause{}
				at, code, internal, unknown = "entries", "internal", true, true
			}
			r.before = func(name string) error {
				if name == at {
					return cause
				}
				return nil
			}
			result, err := s.Apply(context.Background(), ApplyCommand{})
			if result != nil {
				t.Fatal("failed port returned success")
			}
			f := failureFixture(t, err, code, phase, internal, unknown)
			// Do not call errors.Is on the deliberate cycle; it is unbounded.
			if kind != "cyclic" && !errors.Is(f, cause) {
				t.Fatal("dependency cause lost")
			}
		})
	}
}
func TestCancellationAfterPortReturnNeverPublishesResult(t *testing.T) {
	for _, point := range []string{"entries", "prepare", "exchange:0:1", "write:verified", "write:rolled_back"} {
		t.Run(point, func(t *testing.T) {
			s, r := bindFixture(t, "apply")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r.match = point != "write:rolled_back"
			r.after = func(name string) {
				if name == point {
					cancel()
				}
			}
			result, err := s.Apply(ctx, ApplyCommand{})
			if result != nil || !errors.Is(err, context.Canceled) {
				t.Fatalf("late result=%#v error=%v", result, err)
			}
			f, ok := err.(*Failure)
			if !ok || f.Code != "canceled" || f.Internal || f.Uncertain != (point != "entries") {
				t.Fatalf("late cancellation %#v", err)
			}
		})
	}
}

// Inject each controlled post-swap failure once. The real runtime independently
// refuses compensation for unknown effects or lost custody; this symbolic
// table proves the application does not abandon a pair it can still restore.
func TestControlledPostSwapFailuresAlwaysSettle(t *testing.T) {
	for _, point := range []string{"verify:1:alpha-1", "fence", "rename:1:2", "write:new_installed", "matches", "write:verified"} {
		t.Run(point, func(t *testing.T) {
			s, r := bindFixture(t, "apply")
			injected, exchanged := false, false
			r.after = func(name string) {
				if name == "exchange:0:1" {
					exchanged = true
				}
			}
			r.before = func(name string) error {
				if exchanged && !injected && name == point {
					injected = true
					return errors.New("controlled failure")
				}
				return nil
			}
			result, err := s.Apply(context.Background(), ApplyCommand{})
			if !injected || err != nil || result == nil || r.phase != "rolled_back" || r.trees[client.EntryApp].build != r.request.Source {
				t.Fatal("controlled error did not settle", result, err, r.phase, r.trace)
			}
		})
	}
}

// The release updater's classification of an execution failure, row for row
// the former boot cases: unknown when nil, internal or uncertain; a direct
// clean refusal carries its own phase and code; any non-nil failure logs its
// code.
func TestFailureClassifiesForTheUpdater(t *testing.T) {
	var none *Failure
	for _, c := range []struct {
		name        string
		f           *Failure
		unknown     bool
		phase, code string
		refusal     bool
		logged      string
		logs        bool
	}{
		{"clean", &Failure{Phase: "verified", Code: "target_verification"}, false, "verified", "target_verification", true, "target_verification", true},
		{"with-cause", &Failure{Phase: "refused", Code: "journal_invalid", Cause: context.Canceled}, false, "refused", "journal_invalid", true, "journal_invalid", true},
		{"internal", &Failure{Phase: "refused", Code: "internal", Internal: true}, true, "", "", false, "internal", true},
		{"uncertain", &Failure{Phase: "refused", Code: "operation_exists", Uncertain: true}, true, "", "", false, "operation_exists", true},
		{"empty-code", &Failure{Phase: "refused"}, false, "refused", "", true, "", true},
		{"typed-nil", none, true, "", "", false, "", false},
	} {
		phase, code, ok := c.f.UpdaterRefusal()
		outcomePhase, outcomeCode, outcome := c.f.UpdaterOutcome()
		logged, logs := c.f.UpdaterLogCode()
		if c.f.UpdaterUnknown() != c.unknown || phase != c.phase || code != c.code || ok != c.refusal || outcomePhase != phase || outcomeCode != code || outcome != ok || logged != c.logged || logs != c.logs {
			t.Fatalf("%s: unknown %v refusal %q %q %v outcome %q %q %v log %q %v", c.name, c.f.UpdaterUnknown(), phase, code, ok, outcomePhase, outcomeCode, outcome, logged, logs)
		}
	}
}

// The parser's refusal is matched only as the direct value it returns: a
// wrapped or joined one stays internal. The cause keeps the parser error and
// a concurrent cancellation, which does not replace the parser's code.
func TestBindClassifiesTheParserFailure(t *testing.T) {
	typed := func(code string) error { return &inputapp.Failure{Code: code} }
	for _, c := range []struct {
		name     string
		err      error
		code     string
		internal bool
	}{
		{"input", typed("input"), "input", false},
		{"acceptance", typed("acceptance"), "acceptance", false},
		{"canceled", typed("canceled"), "canceled", false},
		{"unavailable", typed("unavailable"), "internal", true},
		{"unknown", typed("private detail"), "internal", true},
		{"wrapped", fmt.Errorf("private: %w", typed("input")), "internal", true},
		{"joined", errors.Join(typed("input"), errors.New("private")), "internal", true},
		{"same input text", errors.New("input"), "internal", true},
		{"same acceptance text", errors.New("acceptance"), "internal", true},
		{"same canceled text", errors.New("canceled"), "internal", true},
		{"declined", declinedRefusal{"refused", false}, "internal", true},
		{"other phase", declinedRefusal{"applied", true}, "internal", true},
		{"nil", nil, "", false},
	} {
		for _, canceled := range []bool{false, true} {
			ctx, cancel := context.WithCancel(context.Background())
			parser := &parserFixture{request: requestFixture("apply"), err: c.err}
			if canceled {
				parser.parse = func(context.Context, []byte) { cancel() }
			}
			s, err := Bind(ctx, []byte("raw"), parser, newRuntime(parser.request))
			cancel()
			if c.err == nil && !canceled {
				if err != nil || s == nil {
					t.Fatalf("%s: bound %v %v", c.name, s, err)
				}
				continue
			}
			code, internal := c.code, c.internal
			if c.err == nil {
				code = "canceled"
			}
			f := failureFixture(t, err, code, "refused", internal, false)
			if s != nil || c.err != nil && !errors.Is(f, c.err) || errors.Is(f, context.Canceled) != canceled {
				t.Fatalf("%s: canceled=%t cause %v", c.name, canceled, f.Cause)
			}
		}
	}
}

// declinedRefusal names a known code without being a confirmed refusal.
type declinedRefusal struct {
	phase string
	valid bool
}

func (declinedRefusal) Error() string { return "input" }
func (r declinedRefusal) UpdaterRefusal() (phase, code string, ok bool) {
	return r.phase, "input", r.valid
}
