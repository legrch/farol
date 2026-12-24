package process

import (
	"crypto/sha256"
	"testing"
)

// A stored result answers for a released command only when it is the
// published one: the same facts and the same bytes of both streams.
func TestReleasedHoldsOnlyThePublishedResult(t *testing.T) {
	published, _, _, _, _ := retainedFixture([]byte("out"), []byte("err"))
	kept := released{stdout: sha256.Sum256(published.Observation.Stdout), stderr: sha256.Sum256(published.Observation.Stderr)}
	facts := published
	facts.Observation.Stdout, facts.Observation.Stderr = nil, nil
	if !kept.holds(published.Clone(), facts) {
		t.Fatal("the published result was refused")
	}
	for name, change := range map[string]func(*TerminalResult){
		"other stdout":    func(r *TerminalResult) { r.Observation.Stdout[0] = 'O' },
		"other stderr":    func(r *TerminalResult) { r.Observation.Stderr[0] = 'E' },
		"swapped streams": func(r *TerminalResult) { o := &r.Observation; o.Stdout, o.Stderr = o.Stderr, o.Stdout },
		"other exit":      func(r *TerminalResult) { *r.Observation.ExitCode++ },
		"other operation": func(r *TerminalResult) { r.Intent.OperationID = "another" },
		"other scope":     func(r *TerminalResult) { r.Scope.ComputerID = "another" },
		"incomplete":      func(r *TerminalResult) { r.Observation.OutputDrained = false },
	} {
		other := published.Clone()
		change(&other)
		if kept.holds(other, facts) {
			t.Error("accepted", name)
		}
	}
}
