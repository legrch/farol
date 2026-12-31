package publication

import "testing"

func TestAdmissionBarredMirrorsTheBar(t *testing.T) {
	h := newHarness(t)
	if h.svc.AdmissionBarred() {
		t.Fatal("a fresh root bars admission")
	}
	h.svc.bar()
	if !h.svc.AdmissionBarred() {
		t.Fatal("a bar does not reach admission")
	}
}
