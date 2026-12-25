package folder

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

const hungRoot = "/farol-folders/a"

// expiring replaces the bound of a command's reads by one the test ends.
func expiring(s *Service) <-chan context.CancelFunc {
	bounds := make(chan context.CancelFunc, 16)
	s.deps.WithTimeout = func(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
		if limit != readLimit {
			return context.WithTimeout(ctx, limit)
		}
		bounded, end := context.WithCancel(ctx)
		bounds <- end
		return bounded, end
	}
	return bounds
}

// receive fails the test instead of waiting for good.
func receive[T any](t *testing.T, from <-chan T, what string) (got T) {
	t.Helper()
	select {
	case got = <-from:
	case <-time.After(5 * time.Second):
		t.Fatal("no", what)
	}
	return got
}

// returned waits until every read that was left to run has returned.
func returned(t *testing.T, s *Service) {
	t.Helper()
	s.mu.lock()
	var left []*reading
	for r := range s.left {
		left = append(left, r)
	}
	s.mu.unlock()
	for _, r := range left {
		receive(t, r.over, "return of the read")
	}
}

// taken counts the claims of the connector's slot that were not given back.
type taken struct{ held int }

func (s *taken) Check() (func(), bool) {
	s.held++
	return func() { s.held-- }, true
}
func (s *taken) Send() (func(), bool)       { return s.Check() }
func (s *taken) Hold(func()) (func(), bool) { return s.Check() }

// writes counts the changes that were asked of the settings.
func (w *world) writes() int {
	return w.called("add") + w.called("check") + w.called("bind") + w.called("verify") + w.called("withdraw")
}

// onFirst hangs the first read of a folder that is made.
func (w *world) onFirst(entered, mounted chan struct{}) {
	first := true
	w.during = func() {
		if first {
			first = false
			entered <- struct{}{}
			<-mounted
		}
	}
}

func (w *world) onMeasurement(entered, mounted chan struct{}) {
	w.entered, w.hung = entered, map[string]chan struct{}{hungRoot: mounted}
}

func checkOf(t *testing.T, s *Service) Outcome {
	return must[*CheckResult](t)(s.Check(context.Background(), CheckCommand{WorkspaceID: folderA})).Outcome
}

func verifyOf(t *testing.T, s *Service) Outcome {
	return verify(t, s, VerifyCommand{WorkspaceID: folderA}).Outcome
}

func TestEveryCommandAnswersAtItsBound(t *testing.T) {
	ctx := context.Background()
	refusal := func(code string) Outcome { return Outcome{Status: Refused, Code: code} }
	lost := Outcome{Status: Unknown, Code: rules.CodeReadFailed}
	for _, one := range []struct {
		name, document, root string
		hang                 func(w *world, entered, mounted chan struct{})
		run                  func(*testing.T, *world, *Service) Outcome
		late, next           Outcome
	}{
		{"add", "ready", "/farol-folders/c",
			func(w *world, entered, mounted chan struct{}) {
				w.entered, w.hung = entered, map[string]chan struct{}{"/farol-folders/c": mounted}
			},
			func(t *testing.T, w *world, s *Service) Outcome {
				picked := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: Picked{Answer: PickChosen, Root: "/farol-folders/c",
					Label: "c", Identity: w.disk["/farol-folders/c"]}}))
				return must[*AddResult](t)(s.Add(ctx, AddCommand{SelectionID: picked.SelectionID})).Outcome
			}, refusal(rules.CodeRootChanged), refusal(rules.CodeRootChanged)},
		{"check while measuring", "ready", hungRoot, (*world).onMeasurement,
			func(t *testing.T, _ *world, s *Service) Outcome { return checkOf(t, s) },
			refusal(rules.CodeReadFailed), refusal(rules.CodeReadFailed)},
		{"check while inspecting", "ready", hungRoot, (*world).onFirst,
			func(t *testing.T, _ *world, s *Service) Outcome { return checkOf(t, s) },
			lost, refusal(rules.CodeReadFailed)},
		{"verify while measuring", "ready", hungRoot, (*world).onMeasurement,
			func(t *testing.T, _ *world, s *Service) Outcome { return verifyOf(t, s) },
			refusal(rules.CodeVerification), refusal(rules.CodeVerification)},
		{"verify while inspecting", "ready", hungRoot, (*world).onFirst,
			func(t *testing.T, _ *world, s *Service) Outcome { return verifyOf(t, s) },
			lost, refusal(rules.CodeVerification)},
		{"verify while measuring again", "ready", hungRoot,
			func(w *world, entered, mounted chan struct{}) {
				w.during = func() { w.onMeasurement(entered, mounted) }
			},
			func(t *testing.T, _ *world, s *Service) Outcome { return verifyOf(t, s) },
			refusal(rules.CodeVerification), refusal(rules.CodeVerification)},
		{"list", "ready", hungRoot, (*world).onFirst,
			func(t *testing.T, _ *world, s *Service) Outcome {
				return must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: folderA})).Outcome
			}, refusal(rules.CodeReadFailed), refusal(rules.CodeReadFailed)},
		{"search", "ready", hungRoot, (*world).onFirst,
			func(t *testing.T, _ *world, s *Service) Outcome {
				return must[*SearchResult](t)(s.Search(ctx, SearchQuery{WorkspaceID: folderA, Pattern: "x"})).Outcome
			}, refusal(rules.CodeReadFailed), refusal(rules.CodeReadFailed)},
		{"preview", "write", hungRoot, (*world).onFirst,
			func(t *testing.T, _ *world, s *Service) Outcome {
				admitted := must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA}))
				expect(t, admitted.Outcome, Done, "")
				return must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: PickChosen,
					Path: admitted.Root + "/a.txt"})).Outcome
			}, refusal(rules.CodeReadFailed), refusal(rules.CodeReadFailed)},
	} {
		t.Run(one.name, func(t *testing.T) {
			w, s := opened(t, one.document)
			slot := &taken{}
			s.deps.Slot = slot
			bounds := expiring(s)
			entered, mounted := make(chan struct{}, 16), make(chan struct{})
			release := func() {
				if mounted != nil {
					close(mounted)
					mounted = nil
				}
			}
			defer release()
			one.hang(w, entered, mounted)
			before := w.doc
			run := func() <-chan Outcome {
				answered := make(chan Outcome, 1)
				go func() { answered <- one.run(t, w, s) }()
				return answered
			}

			first := run()
			receive(t, entered, "read")
			receive(t, bounds, "bound")()
			if got := receive(t, first, "answer at the bound"); got != one.late {
				t.Fatal(got)
			}
			s.mu.lock()
			hung := s.hangs(one.root)
			s.mu.unlock()
			if !hung || slot.held != 0 {
				t.Fatal("hung", hung, "held", slot.held)
			}

			// The same root is refused at once: no bound of it has to end, and
			// nothing is read.
			reads, looks := len(w.calls), w.looked.Load()
			if got := receive(t, run(), "refusal at once"); got != one.next {
				t.Fatal(got)
			}
			if len(w.calls) != reads || w.looked.Load() != looks {
				t.Fatal("read again", w.calls, w.looked.Load())
			}

			release()
			returned(t, s)
			if w.writes() != 0 || w.doc != before || s.preview != nil {
				t.Fatal("the late result was used", w.calls)
			}
			if got := receive(t, run(), "answer once it returned"); got.Status != Done {
				t.Fatal(got)
			}
		})
	}
}

// A read that is given up is told to end, so that nothing below it renews an
// approval for it.
func TestAReadThatIsGivenUpIsToldToEnd(t *testing.T) {
	w, s := opened(t, "ready")
	bounds := expiring(s)
	entered, mounted := make(chan struct{}, 1), make(chan struct{})
	defer close(mounted)
	w.onFirst(entered, mounted)
	answered := make(chan Outcome, 1)
	go func() { answered <- checkOf(t, s) }()
	receive(t, entered, "read")
	if w.told.Err() != nil {
		t.Fatal("ended before its bound")
	}
	receive(t, bounds, "bound")()
	receive(t, answered, "answer")
	if w.told.Err() == nil {
		t.Fatal("still running for its command")
	}
}

// Reads of one root that are within their bound do not refuse each other.
func TestOnlyAReadThatWasGivenUpRefusesTheNext(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	entered, mounted := make(chan struct{}, 1), make(chan struct{})
	w.onFirst(entered, mounted)
	first := make(chan Outcome, 1)
	go func() { first <- checkOf(t, s) }()
	receive(t, entered, "read")
	expect(t, must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: folderA})).Outcome, Done, "")
	close(mounted)
	if got := receive(t, first, "answer"); got.Status != Done {
		t.Fatal(got)
	}
}

// Another read of the root can be given up between a measurement and its
// inspection. The inspection is then not begun: nothing was renewed, so the
// answer is a refusal and nothing is recorded.
func TestAnInspectionThatIsNotBegunRecordsNothing(t *testing.T) {
	w, s := opened(t, "ready")
	other := &reading{root: hungRoot, over: make(chan struct{})}
	mark := func() {
		s.mu.lock()
		defer s.mu.unlock()
		s.left[other] = true
	}
	s.deps.Roots = marking{w, mark}
	expect(t, checkOf(t, s), Refused, rules.CodeReadFailed)
	delete(s.left, other)
	result := verify(t, s, VerifyCommand{WorkspaceID: folderA})
	expect(t, result.Outcome, Refused, rules.CodeVerification)
	if !result.Unread || len(w.calls) != 0 {
		t.Fatal(result.Unread, w.calls)
	}
}

// marking runs mark as a root is measured.
type marking struct {
	*world
	mark func()
}

func (m marking) Identity(root string) (authority.RootIdentity, error) {
	m.mark()
	return m.world.Identity(root)
}

// The launch check and the commands keep one account of what hangs.
func TestTheLaunchCheckAndACommandShareWhatHangs(t *testing.T) {
	w, s := opened(t, "ready")
	bounds := expiring(s)
	entered, mounted := make(chan struct{}, 4), make(chan struct{})
	defer close(mounted)
	w.onFirst(entered, mounted)
	answered := make(chan Outcome, 1)
	go func() { answered <- checkOf(t, s) }()
	receive(t, entered, "read")
	receive(t, bounds, "bound")()
	receive(t, answered, "answer")
	// Beside a command's read the launch check looks at the root no more and
	// does not wait for it.
	w.onMeasurement(entered, mounted)
	result := withdraw(t, s, Facts{})
	if !result.Settled || len(result.Unmeasured) != 1 || result.Unmeasured[0] != folderA || w.looked.Load() != 0 {
		t.Fatal(result.Unmeasured, w.looked.Load())
	}
	receive(t, bounds, "bound of the launch check")

	// A look of the launch check that was given up refuses a command.
	w, s = opened(t, "ready")
	bounds = expiring(s)
	w.onMeasurement(entered, mounted)
	waited := make(chan *WithdrawResult, 1)
	go func() { waited <- withdraw(t, s, Facts{}) }()
	receive(t, entered, "look")
	receive(t, bounds, "bound")()
	receive(t, waited, "launch check")
	expect(t, checkOf(t, s), Refused, rules.CodeReadFailed)
	if w.looked.Load() != 1 || w.called("withdraw") != 0 {
		t.Fatal(w.looked.Load(), w.calls)
	}
}

// An edit is not sent into a root whose read still hangs.
func TestNoEditIsSentIntoARootThatHangs(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "write")
	w.offered = completed
	id := previewed(t, s)
	bounds := expiring(s)
	entered, mounted := make(chan struct{}, 1), make(chan struct{})
	w.onFirst(entered, mounted)
	listed := make(chan Outcome, 1)
	go func() { listed <- must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: folderA})).Outcome }()
	receive(t, entered, "read")
	receive(t, bounds, "bound")()
	receive(t, listed, "answer")
	expect(t, apply(t, s, id).Outcome, Refused, rules.CodeMutationFailed)
	if w.called("edit") != 0 || w.called("release") != 0 || s.editing {
		t.Fatal("sent or held", w.calls, s.editing)
	}
	close(mounted)
	returned(t, s)
	// The refusal consumed the preview.
	expect(t, apply(t, s, id).Outcome, Refused, rules.CodePreviewNotFound)
	s.deps.WithTimeout = context.WithTimeout
	expect(t, apply(t, s, previewed(t, s)).Outcome, Done, "")
	if w.called("edit") != 1 {
		t.Fatal(w.calls)
	}
}

// The resume's measurement ends with its caller and leaves the root as one that
// hangs until the read returns.
func TestAMeasurementEndsWithItsCaller(t *testing.T) {
	w, s := opened(t, "ready")
	entered, mounted := make(chan struct{}, 1), make(chan struct{})
	w.onMeasurement(entered, mounted)
	ctx, leave := context.WithCancel(context.Background())
	measured := make(chan *IdentifyResult, 1)
	go func() { measured <- must[*IdentifyResult](t)(s.Identify(ctx, IdentifyQuery{Root: hungRoot})) }()
	receive(t, entered, "read")
	leave()
	if got := receive(t, measured, "answer"); !got.Unread {
		t.Fatal(got)
	}
	if got := must[*IdentifyResult](t)(s.Identify(context.Background(), IdentifyQuery{Root: hungRoot})); !got.Unread {
		t.Fatal(got)
	}
	close(mounted)
	returned(t, s)
	if got := must[*IdentifyResult](t)(s.Identify(context.Background(), IdentifyQuery{Root: hungRoot})); got.Unread {
		t.Fatal(got)
	}
}
