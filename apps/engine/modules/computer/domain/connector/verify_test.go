package connector

import (
	"strings"
	"testing"
)

const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// unproven is a disclosed state without a receipt; read and listed carry the
// receipt of a folder and of an approval without one.
func unproven() VerificationState {
	check := "check"
	return VerificationState{CheckID: &check, Binding: Binding{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "7"}}
}

func digested(s VerificationState) VerificationState {
	digest := strings.Clone(hash)
	s.ReceiptSHA256 = &digest
	return s
}

func provenExecution() Execution {
	return Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant", TurnID: "turn", Generation: "1"}
}

func read() VerificationState {
	s := digested(unproven())
	s.Receipt = &VerificationReceipt{Binding: s.Binding, Execution: provenExecution(), ChallengeSHA256: hash, WorkspaceID: "work", CallIDSHA256: hash}
	return s
}

func listed() VerificationState {
	s := digested(unproven())
	s.CatalogueReceipt = &CatalogueReceipt{Binding: s.Binding, Execution: provenExecution(), ChallengeSHA256: hash, CallIDSHA256: hash}
	return s
}

func TestAStateIsValidWithinItsLimits(t *testing.T) {
	for name, state := range map[string]func() VerificationState{"unproven": unproven, "read": read, "listed": listed} {
		if s := state(); !s.Valid() {
			t.Error(name)
		}
		s := state()
		if s.CheckID = nil; !s.Valid() {
			t.Error(name, "without a check")
		}
	}
	bad, other := "?", unproven().Binding
	other.ConnectorGeneration = "8"
	for name, tc := range map[string]struct {
		from   func() VerificationState
		breaks func(*VerificationState)
	}{
		"binding":              {unproven, func(s *VerificationState) { s.Binding.BuildID = "" }},
		"check":                {unproven, func(s *VerificationState) { s.CheckID = &bad }},
		"digest of nothing":    {unproven, func(s *VerificationState) { *s = digested(*s) }},
		"digest":               {read, func(s *VerificationState) { s.ReceiptSHA256 = &bad }},
		"no digest":            {read, func(s *VerificationState) { s.ReceiptSHA256 = nil }},
		"receipt binding":      {read, func(s *VerificationState) { s.Receipt.Binding.RuntimeID = bad }},
		"receipt of another":   {read, func(s *VerificationState) { s.Receipt.Binding = other }},
		"receipt execution":    {read, func(s *VerificationState) { s.Receipt.Execution.TaskEpoch = "01" }},
		"receipt challenge":    {read, func(s *VerificationState) { s.Receipt.ChallengeSHA256 = bad }},
		"receipt workspace":    {read, func(s *VerificationState) { s.Receipt.WorkspaceID = "" }},
		"receipt call":         {read, func(s *VerificationState) { s.Receipt.CallIDSHA256 = "" }},
		"both receipts":        {read, func(s *VerificationState) { s.CatalogueReceipt = listed().CatalogueReceipt }},
		"catalogue digest":     {listed, func(s *VerificationState) { s.ReceiptSHA256 = &bad }},
		"catalogue undigested": {listed, func(s *VerificationState) { s.ReceiptSHA256 = nil }},
		"catalogue binding":    {listed, func(s *VerificationState) { s.CatalogueReceipt.Binding.ProfileID = "" }},
		"catalogue of another": {listed, func(s *VerificationState) { s.CatalogueReceipt.Binding = other }},
		"catalogue execution":  {listed, func(s *VerificationState) { s.CatalogueReceipt.Execution.TurnID = bad }},
		"catalogue challenge":  {listed, func(s *VerificationState) { s.CatalogueReceipt.ChallengeSHA256 = bad }},
		"catalogue call":       {listed, func(s *VerificationState) { s.CatalogueReceipt.CallIDSHA256 = bad }},
	} {
		s := tc.from()
		if tc.breaks(&s); s.Valid() {
			t.Error(name)
		}
	}
}
