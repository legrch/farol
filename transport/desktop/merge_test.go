package desktop

import (
	"context"
	"errors"
	"sort"
	"testing"
)

func method(code string) Method {
	return Method{Handle: func(context.Context, Request) (*Outcome, error) {
		return &Outcome{Status: "ok", Code: code}, nil
	}}
}

func names(methods map[string]Method) []string {
	out := make([]string, 0, len(methods))
	for name := range methods {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func call(t *testing.T, m Method) (*Outcome, error) {
	t.Helper()
	return m.Handle(context.Background(), Request{})
}

func TestMergeUnionsSetsWithoutChangingThem(t *testing.T) {
	first := map[string]Method{"a.one": method("first"), "a.two": method("first")}
	second := map[string]Method{"b.one": method("second")}
	merged, err := Merge(first, nil, second, map[string]Method{})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(merged); len(got) != 3 || got[0] != "a.one" || got[1] != "a.two" || got[2] != "b.one" {
		t.Fatalf("union wrong: %v", got)
	}
	if len(first) != 2 || len(second) != 1 {
		t.Fatal("merge changed an input set")
	}
	merged["extra"] = method("extra")
	if _, ok := first["extra"]; ok {
		t.Fatal("merged map aliases an input")
	}
	if out, err := call(t, merged["b.one"]); err != nil || out.Code != "second" {
		t.Fatalf("handler not preserved: %v %v", out, err)
	}
}

func TestMergeOfNothingIsAnEmptyMap(t *testing.T) {
	merged, err := Merge()
	if err != nil || merged == nil || len(merged) != 0 {
		t.Fatalf("empty merge: %v %v", merged, err)
	}
}

func TestMergeRefusesADuplicateInsteadOfReplacingIt(t *testing.T) {
	// The history and retired-archive sets were once merged by plain assignment.
	history := map[string]Method{"chat.history.list": method("history")}
	archive := map[string]Method{"chat.history.list": method("archive"), "chat.retired.read": method("archive")}
	merged, err := Merge(history, archive)
	var conflict *MethodConflictError
	if !errors.As(err, &conflict) || conflict.Name != "chat.history.list" {
		t.Fatalf("duplicate accepted: %v %v", merged, err)
	}
	if merged != nil {
		t.Fatal("a refused merge returned a partial set")
	}
	if conflict.Error() == "" {
		t.Fatal("conflict has no message")
	}
	if _, err := Merge(history, history); err == nil {
		t.Fatal("the same set twice is a duplicate")
	}
}

func TestWhenBuildsOnlyAnEnabledSet(t *testing.T) {
	built := 0
	build := func() map[string]Method { built++; return map[string]Method{"x.on": method("on")} }
	if got := When(false, build); got != nil || built != 0 {
		t.Fatalf("disabled set built: %v %d", got, built)
	}
	if got := When(true, build); len(got) != 1 || built != 1 {
		t.Fatalf("enabled set missing: %v %d", got, built)
	}
	merged, err := Merge(When(false, build), When(true, build))
	if err != nil || len(merged) != 1 {
		t.Fatalf("merge with a disabled set: %v %v", merged, err)
	}
}

func TestGuardRefusesBeforeAndAfterTheHandler(t *testing.T) {
	admitted, calls := true, 0
	handler := Method{Concurrent: true, AfterReply: func(Request, bool) {}, Handle: func(context.Context, Request) (*Outcome, error) {
		calls++
		return &Outcome{Status: "ok"}, nil
	}}
	input := map[string]Method{"core.one": handler}
	unavailable := func() *Outcome { return &Outcome{Status: "unknown", Code: "CLAIM_UNCONFIRMED"} }
	guarded := Guard(input, func() bool { return admitted }, unavailable)
	if !guarded["core.one"].Concurrent || guarded["core.one"].AfterReply == nil {
		t.Fatal("guard dropped a registered field")
	}
	if out, err := call(t, guarded["core.one"]); err != nil || out.Status != "ok" || calls != 1 {
		t.Fatalf("admitted call: %v %v %d", out, err, calls)
	}
	admitted = false
	if out, err := call(t, guarded["core.one"]); err != nil || out.Code != "CLAIM_UNCONFIRMED" || calls != 1 {
		t.Fatalf("refused before the handler ran: %v %v %d", out, err, calls)
	}
	if out, err := call(t, input["core.one"]); err != nil || out.Status != "ok" || calls != 2 {
		t.Fatal("guard changed the input map")
	}
}

func TestGuardRefusesWhenTheClaimIsLostDuringTheHandler(t *testing.T) {
	admitted := true
	fail := errors.New("handler failed")
	handler := Method{Handle: func(context.Context, Request) (*Outcome, error) {
		admitted = false
		return &Outcome{Status: "ok"}, fail
	}}
	guarded := Guard(map[string]Method{"core.two": handler}, func() bool { return admitted }, func() *Outcome { return &Outcome{Status: "unknown", Code: "LOST"} })
	out, err := call(t, guarded["core.two"])
	if err != nil || out.Code != "LOST" {
		t.Fatalf("a result computed after the claim was lost was returned: %v %v", out, err)
	}
	admitted = true
	handler.Handle = func(context.Context, Request) (*Outcome, error) { return nil, fail }
	guarded = Guard(map[string]Method{"core.two": handler}, func() bool { return true }, func() *Outcome { return nil })
	if _, err := call(t, guarded["core.two"]); !errors.Is(err, fail) {
		t.Fatalf("a held guard must pass the handler error through: %v", err)
	}
}

func TestGuardOfNothingIsEmpty(t *testing.T) {
	if got := Guard(nil, func() bool { return true }, nil); got == nil || len(got) != 0 {
		t.Fatalf("guard of nil: %v", got)
	}
}

func TestGuardKeepsAMissingHandlerMissing(t *testing.T) {
	guarded := Guard(map[string]Method{"core.none": {}, "core.some": method("x")}, func() bool { return true }, func() *Outcome { return nil })
	none, present := guarded["core.none"]
	if !present || len(guarded) != 2 {
		t.Fatalf("guard dropped the method with no handler instead of leaving it for validation: %v", names(guarded))
	}
	if none.Handle != nil {
		t.Fatal("guard wrapped a nil handler, hiding it from registration validation")
	}
	if guarded["core.some"].Handle == nil {
		t.Fatal("guard dropped a handler")
	}
	register := func(m Method) error {
		_, err := New(Config{BuildID: "build", ProfileID: "test", Generation: "generation", Methods: map[string]Method{"chat.retired.list": m}})
		return err
	}
	if err := register(guarded["core.some"]); err != nil {
		t.Fatalf("control registration failed: %v", err)
	}
	if err := register(guarded["core.none"]); err == nil {
		t.Fatal("server accepted a guarded method with no handler")
	}
}

func TestGuardWhenLeavesADisabledSetUnguarded(t *testing.T) {
	input := map[string]Method{"core.one": method("own")}
	asked := 0
	admitted := func() bool { asked++; return false }
	unavailable := func() *Outcome { return &Outcome{Status: "unknown", Code: "LOST"} }
	open := GuardWhen(false, input, admitted, unavailable)
	if out, err := call(t, open["core.one"]); err != nil || out.Code != "own" || asked != 0 {
		t.Fatal("disabled guard refused or asked", out, err, asked)
	}
	guarded := GuardWhen(true, input, admitted, unavailable)
	if out, err := call(t, guarded["core.one"]); err != nil || out.Code != "LOST" || asked != 1 {
		t.Fatal("enabled guard admitted", out, err, asked)
	}
}
