package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

func TestShapedResult(t *testing.T) {
	boom := errors.New("boom")
	t.Run("error passes through before any shape check", func(t *testing.T) {
		out, err := ShapedResult("ChatArchiveListRequest", map[string]any{"bad": 1}, boom)
		if out != nil || err != boom {
			t.Fatal("error not passed through", out, err)
		}
	})
	t.Run("unmarshalable value is an error", func(t *testing.T) {
		out, err := ShapedResult("ChatArchiveListRequest", make(chan int), nil)
		if out != nil || err == nil {
			t.Fatal("unmarshalable value admitted", out, err)
		}
	})
	t.Run("invalid response shape is an error", func(t *testing.T) {
		out, err := ShapedResult("ChatArchiveListRequest", map[string]any{"after": 1}, nil)
		if out != nil || err == nil {
			t.Fatal("invalid response shape admitted", out, err)
		}
	})
	t.Run("unknown shape is an error", func(t *testing.T) {
		out, err := ShapedResult("NoSuchShape", wire.ChatArchiveListRequest{}, nil)
		if out != nil || err == nil {
			t.Fatal("unknown shape admitted", out, err)
		}
	})
	t.Run("ok carries the marshaled value", func(t *testing.T) {
		cursor := strings.Repeat("a", 64)
		out, err := ShapedResult("ChatArchiveListRequest", wire.ChatArchiveListRequest{After: cursor}, nil)
		if err != nil || out == nil || out.Status != "ok" || out.Code != "" || string(out.Data) != `{"after":"`+cursor+`"}` {
			t.Fatal("ok outcome changed", out, err)
		}
		if !json.Valid(out.Data) {
			t.Fatal("data is not JSON")
		}
	})
}

// codedTest has the Kind and FailureCode shape of a module failure type such as
// authority.Failure. Its Code field is why the code method is FailureCode.
type codedTest struct {
	Code string
	kind failure.Kind
}

func (c *codedTest) Error() string {
	if c == nil {
		return ""
	}
	return c.Code
}

func (c *codedTest) Kind() failure.Kind {
	if c == nil {
		return failure.Unknown
	}
	return c.kind
}

func (c *codedTest) FailureCode() string {
	if c == nil {
		return ""
	}
	return c.Code
}

func refusal(code string) *codedTest { return &codedTest{Code: code, kind: failure.Refused} }

// uncodedTest is classified but has no code, as release failure types are.
type uncodedTest struct{ kind failure.Kind }

func (u *uncodedTest) Error() string      { return "uncoded" }
func (u *uncodedTest) Kind() failure.Kind { return u.kind }

// unclassifiedTest carries a Code field and no classification.
type unclassifiedTest struct{ Code string }

func (u *unclassifiedTest) Error() string { return u.Code }

// storeWrapperTest has the shape of the access-store failure wrappers: it joins
// a coded refusal with its cause on Unwrap and classifies itself, Unknown when
// the outcome may have happened and Refused otherwise.
type storeWrapperTest struct {
	unknown bool
	cause   error
}

func (e *storeWrapperTest) Error() string { return "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" }
func (e *storeWrapperTest) Unwrap() error {
	return errors.Join(refusal("COMPUTER_AUTHORITY_STORE_UNAVAILABLE"), e.cause)
}
func (e *storeWrapperTest) Kind() failure.Kind {
	if e == nil || e.unknown {
		return failure.Unknown
	}
	return failure.Refused
}

// replacedIngressOutcome is the algorithm that Result replaces, with
// authority.Failure swapped for the test-local type of the same shape.
func replacedIngressOutcome(value any, err error) (*Outcome, error) {
	if err != nil {
		var f *codedTest
		if errors.As(err, &f) {
			return &Outcome{Status: "refused", Code: f.Code}, nil
		}
		return nil, err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return &Outcome{Status: "ok", Data: raw}, nil
}

// summary names what a caller observes: the outcome, or whether the original
// error passed through unchanged (unknown) or another error came back.
func summary(out *Outcome, err, input error) (text string) {
	defer func() {
		if recover() != nil {
			text = "panic"
		}
	}()
	switch {
	case out != nil && err == nil:
		return out.Status + ":" + out.Code + ":" + string(out.Data)
	case out == nil && err != nil && err == input:
		return "unknown"
	case out == nil && err != nil:
		return "error"
	}
	return fmt.Sprintf("invalid:%v:%v", out, err)
}

func TestResultMatchesTheReplacedAuthorityMapping(t *testing.T) {
	codedA, codedB := refusal("CODE_A"), refusal("CODE_B")
	deep := error(refusal("DEEP"))
	for i := 0; i < 200; i++ {
		deep = fmt.Errorf("layer %d: %w", i, deep)
	}
	rows := []struct {
		name     string
		value    any
		err      error
		intended string // empty: the new result must equal the replaced one
		want     string // the new result of an intended deviation
	}{
		{name: "nil error with a valid value", value: map[string]int{"a": 1}},
		{name: "nil error with an unmarshalable value", value: make(chan int)},
		{name: "direct coded refusal", err: codedA},
		{name: "wrapped once", err: fmt.Errorf("x: %w", codedA)},
		{name: "wrapped twice", err: fmt.Errorf("y: %w", fmt.Errorf("x: %w", codedA))},
		{name: "join of two coded refusals, first code wins", err: errors.Join(codedA, codedB)},
		{
			name: "typed-nil coded pointer inside a non-nil error", err: fmt.Errorf("x: %w", (*codedTest)(nil)),
			intended: "the replaced mapper dereferenced a nil pointer; a nil classified node is Unknown", want: "unknown",
		},
		{name: "plain error", err: errors.New("plain")},
		{name: "unclassified struct error with a Code field", err: &unclassifiedTest{Code: "NOT_CLASSIFIED"}},
		{
			name: "failure.Error Refused", err: failure.New(failure.Refused, "KERNEL_REFUSED"),
			intended: "the replaced mapper did not recognise *failure.Error", want: "refused:KERNEL_REFUSED:",
		},
		{
			name: "failure.Error Unavailable", err: failure.New(failure.Unavailable, "KERNEL_UNAVAILABLE"),
			intended: "the replaced mapper did not recognise *failure.Error", want: "unavailable:KERNEL_UNAVAILABLE:",
		},
		{name: "failure.Error Failed", err: failure.New(failure.Failed, "KERNEL_FAILED")},
		{name: "failure.Error Unknown", err: failure.New(failure.Unknown, "KERNEL_UNKNOWN")},
		{
			name: "failure.Wrap over a plain cause", err: failure.Wrap(failure.Refused, "KERNEL_WRAPPED", errors.New("plain cause")),
			intended: "the replaced mapper did not recognise *failure.Error", want: "refused:KERNEL_WRAPPED:",
		},
		{
			name: "graph over 128 nodes", err: deep,
			intended: "a graph past the walk budget cannot be shown free of an unknown effect", want: "unknown",
		},
		{name: "classified store wrapper over an unclassified cause", err: fmt.Errorf("x: %w", &storeWrapperTest{cause: errors.New("native cause")})},
		{name: "classified store wrapper without a cause", err: &storeWrapperTest{}},
		{name: "classified store wrapper over a joined cause", err: &storeWrapperTest{cause: errors.Join(errors.New("a"), errors.New("b"))}},
		{
			name: "outcome-unknown store wrapper over an unclassified cause", err: &storeWrapperTest{unknown: true, cause: errors.New("native cause")},
			intended: "an outcome-unknown commit was reported as refused; AGENTS.md forbids reinterpreting an unknown outcome", want: "unknown",
		},
		{
			name: "outcome-unknown store wrapper without a cause", err: &storeWrapperTest{unknown: true},
			intended: "an outcome-unknown commit was reported as refused; AGENTS.md forbids reinterpreting an unknown outcome", want: "unknown",
		},
		{
			name: "unknown-effect code classified Unknown, direct", err: &codedTest{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", kind: failure.Unknown},
			intended: "an unknown effect is never a refusal (AGENTS.md, ADR-0002 §9)", want: "unknown",
		},
		{
			name: "unknown-effect code wrapped", err: fmt.Errorf("x: %w", &codedTest{Code: "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED", kind: failure.Unknown}),
			intended: "an unknown effect is never a refusal (AGENTS.md, ADR-0002 §9)", want: "unknown",
		},
		{
			name: "unknown-effect code joined with an ordinary refusal", err: errors.Join(codedA, &codedTest{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", kind: failure.Unknown}),
			intended: "an unknown effect is never a refusal (AGENTS.md, ADR-0002 §9)", want: "unknown",
		},
		{
			name: "join of a coded refusal and a plain error", err: errors.Join(codedA, errors.New("plain")),
			intended: "ADR-0002 section 9 never reports a graph with an unclassified branch as a clean refusal", want: "unknown",
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			oldOut, oldErr := func() (out *Outcome, err error) {
				defer func() {
					if recover() != nil {
						out, err = nil, errors.New("panic")
					}
				}()
				return replacedIngressOutcome(row.value, row.err)
			}()
			old := summary(oldOut, oldErr, row.err)
			if oldErr != nil && oldErr.Error() == "panic" {
				old = "panic"
			}
			out, err := Result(row.value, row.err)
			got := summary(out, err, row.err)
			t.Logf("replaced: %s | new: %s", old, got)
			if row.intended == "" {
				if got != old {
					t.Fatalf("new %q, replaced %q", got, old)
				}
				return
			}
			if got != row.want {
				t.Fatalf("intended deviation (%s): new %q, want %q", row.intended, got, row.want)
			}
			if got == old {
				t.Fatalf("row is marked intended but equals the replaced result %q", old)
			}
		})
	}
}

func TestResult(t *testing.T) {
	plain := errors.New("plain")
	unavailable := &codedTest{Code: "NOT_READY", kind: failure.Unavailable}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"refused with its code", fmt.Errorf("x: %w", refusal("R")), "refused:R:"},
		{"unavailable with its code", fmt.Errorf("x: %w", unavailable), "unavailable:NOT_READY:"},
		{"empty code is unknown", refusal(""), "unknown"},
		{"empty kernel code is unknown", failure.New(failure.Refused, ""), "unknown"},
		{"unknown kind is unknown", &codedTest{Code: "U", kind: failure.Unknown}, "unknown"},
		{"failed kind is unknown", &codedTest{Code: "F", kind: failure.Failed}, "unknown"},
		{"unknown cause under a refusal is unknown", failure.Wrap(failure.Refused, "R", failure.New(failure.Unknown, "U")), "unknown"},
		{"first code disagrees with the graph kind", errors.Join(unavailable, refusal("R")), "unknown"},
		{"first code agrees with the graph kind", errors.Join(refusal("R"), unavailable), "refused:R:"},
		{"classified node without a code does not hide a coded one", errors.Join(&uncodedTest{kind: failure.Refused}, refusal("R")), "refused:R:"},
		{"classified node without any code is unknown", &uncodedTest{kind: failure.Refused}, "unknown"},
		{"nested join takes the first code in depth-first order", errors.Join(errors.Join(refusal("FIRST")), refusal("SECOND")), "refused:FIRST:"},
		{"plain error is unknown", plain, "unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := Result(nil, c.err)
			if got := summary(out, err, c.err); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
	t.Run("ok carries the marshaled value", func(t *testing.T) {
		out, err := Result(map[string]int{"a": 1}, nil)
		if err != nil || out == nil || out.Status != "ok" || out.Code != "" || string(out.Data) != `{"a":1}` {
			t.Fatal("ok outcome changed", out, err)
		}
	})
}

// An authority failure whose code says the effect is unknown or unconfirmed is
// never reported as a refusal by the shared mapper, in any wrapping.
func TestUnknownEffectAuthorityFailuresStayUnknown(t *testing.T) {
	refused := authority.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")
	for _, unknown := range []*authority.Failure{
		authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace"),
		authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store"),
		authority.Fail("COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED", "connector-owner"),
	} {
		for name, err := range map[string]error{
			"direct":        unknown,
			"wrapped":       fmt.Errorf("x: %w", unknown),
			"joined after":  errors.Join(refused, unknown),
			"joined before": errors.Join(unknown, refused),
		} {
			out, got := Result(nil, err)
			if out != nil || got != err {
				t.Fatalf("%s from %s, %s: mapped to %+v, %v", unknown.Code, unknown.Source, name, out, got)
			}
		}
	}
	out, err := Result(nil, fmt.Errorf("x: %w", refused))
	if err != nil || out == nil || out.Status != "refused" || out.Code != "WORKSPACE_PATH_REFUSED" {
		t.Fatalf("ordinary refusal mapped to %+v, %v", out, err)
	}
}

// describedTest is a coded failure that shows more than its code.
type describedTest struct {
	*codedTest
	data string
}

func (d describedTest) FailureData() json.RawMessage { return json.RawMessage(d.data) }

// The data a module gives its refusal reaches the caller with the code, and
// never makes a refusal of an outcome that is not known.
func TestResultCarriesTheDataOfARefusal(t *testing.T) {
	refused := describedTest{codedTest: refusal("DENIED"), data: `{"why":"policy"}`}
	out, err := Result(nil, fmt.Errorf("read: %w", refused))
	if err != nil || out.Status != "refused" || out.Code != "DENIED" || string(out.Data) != refused.data {
		t.Fatal(out, err)
	}
	if out, err := Result(nil, refusal("DENIED")); err != nil || out.Data != nil {
		t.Fatal("data nobody gave", out, err)
	}
	for _, uncertain := range []error{
		errors.Join(refused, errors.New("no answer")),
		failure.Wrap(failure.Unknown, "unknown", refused),
		describedTest{codedTest: &codedTest{Code: "DENIED", kind: failure.Failed}, data: refused.data},
	} {
		if out, err := Result(nil, uncertain); out != nil || err != uncertain {
			t.Fatal("an unknown outcome became an answer", out, err)
		}
	}
}
