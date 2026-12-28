package connector

import (
	"strings"
	"testing"
)

func verified() VerificationState {
	hash, check := strings.Repeat("a", 64), "check"
	binding := Binding{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "7"}
	execution := Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant", TurnID: "turn", Generation: "1"}
	return VerificationState{Binding: binding, CheckID: &check, ReceiptSHA256: &hash,
		Receipt:          &VerificationReceipt{Binding: binding, Execution: execution, ChallengeSHA256: hash, WorkspaceID: "work", CallIDSHA256: hash},
		CatalogueReceipt: &CatalogueReceipt{Binding: binding, Execution: execution, ChallengeSHA256: hash, CallIDSHA256: hash}}
}

// Every member of a state is judged, and those it may leave out only where
// they are there.
func TestAStateIsValidWithinItsLimits(t *testing.T) {
	if s := verified(); !s.Valid() {
		t.Fatal(s)
	}
	if s := (VerificationState{Binding: verified().Binding}); !s.Valid() {
		t.Fatal("a state without a receipt is refused")
	}
	bad := "?"
	for name, breaks := range map[string]func(*VerificationState){
		"binding":             func(s *VerificationState) { s.Binding.BuildID = "" },
		"check":               func(s *VerificationState) { s.CheckID = &bad },
		"digest":              func(s *VerificationState) { s.ReceiptSHA256 = &bad },
		"receipt binding":     func(s *VerificationState) { s.Receipt.Binding.RuntimeID = bad },
		"receipt execution":   func(s *VerificationState) { s.Receipt.Execution.TaskEpoch = "01" },
		"receipt challenge":   func(s *VerificationState) { s.Receipt.ChallengeSHA256 = bad },
		"receipt workspace":   func(s *VerificationState) { s.Receipt.WorkspaceID = "" },
		"receipt call":        func(s *VerificationState) { s.Receipt.CallIDSHA256 = "" },
		"catalogue binding":   func(s *VerificationState) { s.CatalogueReceipt.Binding.ProfileID = "" },
		"catalogue execution": func(s *VerificationState) { s.CatalogueReceipt.Execution.TurnID = bad },
		"catalogue challenge": func(s *VerificationState) { s.CatalogueReceipt.ChallengeSHA256 = bad },
		"catalogue call":      func(s *VerificationState) { s.CatalogueReceipt.CallIDSHA256 = bad },
	} {
		s := verified()
		breaks(&s)
		if s.Valid() {
			t.Error(name)
		}
	}
}
