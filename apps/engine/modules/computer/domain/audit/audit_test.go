package audit

import "testing"

func TestALineHoldsTheBytesTheFirstWriterWrote(t *testing.T) {
	code, ms := "OPERATION_IO_FAILED", int64(3)
	entry := Entry{ID: "i", At: 5, Source: "You", Kind: "general.update", Outcome: "failed", Code: &code, DurationMs: &ms}
	want := `{"id":"i","at":5,"source":"You","kind":"general.update","target":{},"outcome":"failed","code":"OPERATION_IO_FAILED","durationMs":3}` + "\n"
	if got := string(Line(entry)); got != want {
		t.Fatalf("line %q", got)
	}
	name := "a<b>&c"
	entry = Entry{ID: "i", Source: "You", Kind: "k", Target: Target{Workspace: &name}, Outcome: "done", Execution: &Execution{Schema: "farol.operation/2"}}
	want = `{"id":"i","at":0,"source":"You","kind":"k","target":{"workspace":"a<b>&c"},"outcome":"done","code":null,"durationMs":null,"schema":"farol.operation/2","operationRef":null,"subjectRef":null,"timing":null,"exit":null,"executionFacts":null}` + "\n"
	if got := string(Line(entry)); got != want {
		t.Fatalf("execution line %q", got)
	}
}
