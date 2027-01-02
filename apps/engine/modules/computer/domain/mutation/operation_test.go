package mutation

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func digest(c string) string { return strings.Repeat(c, 64) }
func hash(c string) *string  { v := digest(c); return &v }
func expectCode(t *testing.T, err error, code, source string) {
	t.Helper()
	var f *domain.AuthorityFailure
	if !errors.As(err, &f) || f.Code != code || f.Source != source || f.Retry != "never" {
		t.Fatalf("got %v, want %s/%s/never", err, code, source)
	}
}
func TestCreateOnlyAndExactHashPreconditions(t *testing.T) {
	create := Write{
		RelativePath: "new/file.md",
		Content:      "",
	}
	if err := CheckPrecondition(create, nil); err != nil {
		t.Fatal(err)
	}
	expectCode(t, CheckPrecondition(create, hash("a")), "WORKSPACE_MUTATION_CONFLICT", "native-workspace")
	overwrite := Write{
		RelativePath:   "README.md",
		Content:        "new",
		ExpectedSHA256: hash("a"),
	}
	if err := CheckPrecondition(overwrite, hash("a")); err != nil {
		t.Fatal(err)
	}
	expectCode(t, CheckPrecondition(overwrite, nil), "WORKSPACE_MUTATION_CONFLICT", "native-workspace")
	expectCode(t, CheckPrecondition(overwrite, hash("b")), "WORKSPACE_MUTATION_CONFLICT", "native-workspace")
	edit := Edit{
		RelativePath:   "README.md",
		ExpectedSHA256: digest("a"),
		Edits: []TextEdit{{
			OldText: "old",
			NewText: "new",
		}},
	}
	expectCode(t, CheckPrecondition(edit, nil), "WORKSPACE_NOT_FOUND", "native-workspace")
	if err := CheckPrecondition(edit, hash("a")); err != nil {
		t.Fatal(err)
	}
	malformed := "private malformed observation"
	expectCode(t, CheckPrecondition(edit, &malformed), "WORKSPACE_HELPER_FAILED", "native-workspace")
}

func TestRemoveRequiresExactPathAndExistingPreimage(t *testing.T) {
	op := Remove{
		RelativePath:   "notes/a.md",
		ExpectedSHA256: digest("a"),
	}
	if err := CheckPrecondition(op, hash("a")); err != nil {
		t.Fatal(err)
	}
	expectCode(t, CheckPrecondition(op, nil), "WORKSPACE_NOT_FOUND", "native-workspace")
	expectCode(t, CheckPrecondition(op, hash("b")), "WORKSPACE_MUTATION_CONFLICT", "native-workspace")
	expectCode(t, ValidateInput(Remove{
		RelativePath:   "../outside",
		ExpectedSHA256: digest("a"),
	}), "COMPUTER_INVALID_REQUEST", "contract")
	expectCode(t, ValidateInput(Remove{
		RelativePath:   "file",
		ExpectedSHA256: "",
	}), "COMPUTER_INVALID_REQUEST", "contract")
	receipt := Receipt{
		Operation:    RemoveKind,
		RelativePath: op.RelativePath,
		BeforeSHA256: hash("a"),
	}
	if !ValidNativeReceipt(receipt, op) {
		t.Fatal("valid removal receipt refused")
	}
	receipt.AfterSHA256 = digest("a")
	if ValidStoredReceipt(receipt) {
		t.Fatal("removed file claimed an after hash")
	}
}
func TestInputPathHashAndEditBounds(t *testing.T) {
	for _, path := range []string{"", ".", "/absolute", "a/../b", "a//b", "a/./b", "a/", "a\\b", "a\x00b", "a\nb", strings.Repeat("😀", 2049)} {
		expectCode(t, ValidateInput(Write{RelativePath: path}), "COMPUTER_INVALID_REQUEST", "contract")
	}
	for _, op := range []Operation{nil, Write{
		RelativePath: "a",
		Content:      "\x00",
	}, Write{
		RelativePath:   "a",
		ExpectedSHA256: hash("A"),
	}, Write{
		RelativePath: "a",
		Content:      string([]byte{255}),
	}, Edit{
		RelativePath:   "a",
		ExpectedSHA256: digest("a"),
	}, Edit{
		RelativePath:   "a",
		ExpectedSHA256: digest("a"),
		Edits: []TextEdit{{
			OldText: "",
			NewText: "new",
		}},
	}, Edit{
		RelativePath:   "a",
		ExpectedSHA256: digest("a"),
		Edits: []TextEdit{{
			OldText: "same",
			NewText: "same",
		}},
	}} {
		expectCode(t, ValidateInput(op), "COMPUTER_INVALID_REQUEST", "contract")
	}
	edits := make([]TextEdit, 256)
	for i := range edits {
		edits[i] = TextEdit{
			OldText: "old",
			NewText: "new",
		}
	}
	if err := ValidateInput(Edit{
		RelativePath:   "a",
		ExpectedSHA256: digest("a"),
		Edits:          edits,
	}); err != nil {
		t.Fatal(err)
	}
	expectCode(t, ValidateInput(Edit{
		RelativePath:   "a",
		ExpectedSHA256: digest("a"),
		Edits: append(edits, TextEdit{
			OldText: "old",
			NewText: "new",
		}),
	}), "COMPUTER_INVALID_REQUEST", "contract")
}
func TestInputUTF16AndNativeUTF8ByteLimitsRemainSeparate(t *testing.T) {
	exact := Write{
		RelativePath: "a",
		Content:      strings.Repeat("x", MaxBytes),
	}
	if err := ValidateInput(exact); err != nil {
		t.Fatal(err)
	}
	if err := ValidateNative(exact); err != nil {
		t.Fatal(err)
	}
	exact.Content += "x"
	expectCode(t, ValidateInput(exact), "COMPUTER_INVALID_REQUEST", "contract")
	multi := Write{
		RelativePath: "a",
		Content:      strings.Repeat("é", MaxBytes/2+1),
	}
	if err := ValidateInput(multi); err != nil {
		t.Fatal("request unexpectedly imposed the native byte ceiling")
	}
	expectCode(t, ValidateNative(multi), "WORKSPACE_INVALID_REQUEST", "native-workspace")
	edit := Edit{
		RelativePath:   "a",
		ExpectedSHA256: digest("a"),
		Edits: []TextEdit{{
			OldText: strings.Repeat("x", MaxBytes/2),
			NewText: strings.Repeat("y", MaxBytes/2),
		}},
	}
	if err := ValidateNative(edit); err != nil {
		t.Fatal(err)
	}
	edit.Edits[0].NewText += "y"
	if err := ValidateInput(edit); err != nil {
		t.Fatal(err)
	}
	expectCode(t, ValidateNative(edit), "WORKSPACE_INVALID_REQUEST", "native-workspace")
}
func TestOperationCopiesDoNotAliasHashOrOrderedEdits(t *testing.T) {
	original := Write{
		RelativePath:   "a",
		ExpectedSHA256: hash("a"),
	}
	copy := original.Clone().(Write)
	*original.ExpectedSHA256 = digest("b")
	if *copy.ExpectedSHA256 != digest("a") {
		t.Fatal("hash alias")
	}
	edit := Edit{
		RelativePath:   "a",
		ExpectedSHA256: digest("a"),
		Edits: []TextEdit{{
			OldText: "one",
			NewText: "1",
		}, {
			OldText: "two",
			NewText: "2",
		}},
	}
	saved := edit.Clone().(Edit)
	edit.Edits[0] = edit.Edits[1]
	if saved.Edits[0].OldText != "one" || saved.Edits[1].OldText != "two" {
		t.Fatal("edit order/clone lost")
	}
}
func TestNativeReceiptShapeMatchesActiveAdapterWithoutInventedHashProof(t *testing.T) {
	op := Write{
		RelativePath:   "a",
		ExpectedSHA256: hash("a"),
	}
	r := Receipt{
		Operation:    WriteKind,
		RelativePath: "a",
		BeforeSHA256: hash("b"),
		AfterSHA256:  digest("c"),
	}
	// TS parsing validates shape and correlation, not the before-hash relation.
	if !ValidNativeReceipt(r, op) {
		t.Fatal("introduced stronger receipt semantics")
	}
	r.Replacements = 1
	if ValidNativeReceipt(r, op) {
		t.Fatal("write replacements accepted")
	}
	r.Replacements = 0
	r.RelativePath = "other"
	if ValidNativeReceipt(r, op) {
		t.Fatal("crossed path accepted")
	}
	edit := Edit{
		RelativePath:   "a",
		ExpectedSHA256: digest("a"),
		Edits:          []TextEdit{{OldText: "old", NewText: "new"}},
	}
	r.Operation = EditKind
	r.RelativePath = "a"
	if ValidNativeReceipt(r, edit) {
		t.Fatal("zero-edit native receipt accepted")
	}
	r.Replacements = 1
	if !ValidNativeReceipt(r, edit) {
		t.Fatal("valid edit receipt refused")
	}
	r.Bytes = MaxBytes + 1
	if ValidStoredReceipt(r) {
		t.Fatal("oversized receipt")
	}
}

// Pure journal values only. These tests do not establish execution authority.
func connectorV3Binding() Binding {
	return Binding{
		Identity: Identity{
			Scope:       ScopeConnector,
			OperationID: "op",
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		ComputerGeneration: 7,
		WorkspaceID:        "work",
		RelativePath:       "file.md",
		RequestDigest:      digest("a"),
		Connector: ConnectorOrigin{
			Client:              identity.ChatGPT,
			BuildID:             "build",
			BackendGeneration:   "backend",
			RuntimeID:           "runtime",
			ConnectorGeneration: 2,
			SessionID:           "session",
			TaskID:              "task",
			ParticipantID:       "participant",
			TurnID:              "turn",
			CallID:              "call",
			TaskEpoch:           3,
			Generation:          4,
			Operation:           WriteKind,
		},
	}
}

func TestConnectorV3IdentityRejectsMissingAndMixedFields(t *testing.T) {
	b := connectorV3Binding()
	if !ValidIdentity(b.Identity) || !b.Connector.Valid() {
		t.Fatal("canonical connector identity/origin rejected")
	}
	for name, change := range map[string]func(*Identity){
		"scope":              func(i *Identity) { i.Scope = "connector" },
		"operation":          func(i *Identity) { i.OperationID = "" },
		"owner":              func(i *Identity) { i.OwnerID = "" },
		"profile":            func(i *Identity) { i.ProfileID = "" },
		"computer":           func(i *Identity) { i.ComputerID = "" },
		"legacy-session":     func(i *Identity) { i.SessionID = "session" },
		"legacy-task":        func(i *Identity) { i.TaskID = "task" },
		"legacy-epoch":       func(i *Identity) { i.TaskEpoch = 1 },
		"legacy-participant": func(i *Identity) { i.ParticipantID = "participant" },
	} {
		t.Run(name, func(t *testing.T) {
			b := connectorV3Binding()
			change(&b.Identity)
			if ValidIdentity(b.Identity) {
				t.Fatal("missing/mixed stable identity accepted")
			}
			got, err := NewPrepared(b)
			if got != nil {
				t.Fatal("invalid state returned")
			}
			expectState(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
		})
	}
}

func TestConnectorV3OriginBoundsAndLegacyExclusion(t *testing.T) {
	fields := map[string]func(*ConnectorOrigin, string){
		"build":       func(o *ConnectorOrigin, v string) { o.BuildID = v },
		"backend":     func(o *ConnectorOrigin, v string) { o.BackendGeneration = v },
		"runtime":     func(o *ConnectorOrigin, v string) { o.RuntimeID = v },
		"session":     func(o *ConnectorOrigin, v string) { o.SessionID = v },
		"task":        func(o *ConnectorOrigin, v string) { o.TaskID = v },
		"participant": func(o *ConnectorOrigin, v string) { o.ParticipantID = v },
		"turn":        func(o *ConnectorOrigin, v string) { o.TurnID = v },
		"call":        func(o *ConnectorOrigin, v string) { o.CallID = v },
	}
	for name, set := range fields {
		t.Run(name, func(t *testing.T) {
			for _, value := range []string{strings.Repeat("x", 120), strings.Repeat("😀", 60)} {
				b := connectorV3Binding()
				set(&b.Connector, value)
				if !b.Connector.Valid() {
					t.Fatal("120 UTF-16 units rejected")
				}
				if _, err := NewPrepared(b); err != nil {
					t.Fatal(err)
				}
			}
			for _, value := range []string{"", strings.Repeat("x", 121), strings.Repeat("😀", 60) + "x", string([]byte{0xff})} {
				b := connectorV3Binding()
				set(&b.Connector, value)
				if b.Connector.Valid() {
					t.Fatal("invalid origin identifier accepted")
				}
				got, err := NewPrepared(b)
				if got != nil {
					t.Fatal("invalid origin restored")
				}
				expectState(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
			}
		})
	}
	for name, set := range map[string]func(*Binding, uint64){
		"connector-generation": func(b *Binding, v uint64) { b.Connector.ConnectorGeneration = v },
		"task-epoch":           func(b *Binding, v uint64) { b.Connector.TaskEpoch = v },
		"generation":           func(b *Binding, v uint64) { b.Connector.Generation = v },
		"computer-generation":  func(b *Binding, v uint64) { b.ComputerGeneration = v },
	} {
		t.Run(name, func(t *testing.T) {
			for _, value := range []uint64{0, 1, MaxSafeInteger, MaxSafeInteger + 1, ^uint64(0)} {
				b := connectorV3Binding()
				set(&b, value)
				got, err := NewPrepared(b)
				valid := value <= MaxSafeInteger
				if name == "connector-generation" {
					valid = value > 0
				}
				if valid {
					if err != nil || got == nil {
						t.Fatalf("valid value %d rejected: %v", value, err)
					}
				} else {
					if got != nil {
						t.Fatal("invalid numeric origin restored")
					}
					expectState(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
				}
			}
		})
	}
	for _, kind := range []Kind{WriteKind, EditKind, "", "read"} {
		b := connectorV3Binding()
		b.Connector.Operation = kind
		got, err := NewPrepared(b)
		if kind == WriteKind || kind == EditKind {
			if err != nil || got == nil {
				t.Fatal("write/edit rejected", err)
			}
		} else {
			if got != nil {
				t.Fatal("unsupported origin operation restored")
			}
			expectState(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
		}
	}
	for name, b := range map[string]Binding{
		"v1":         binding(),
		"v2":         ownerBinding(),
		"v3-missing": connectorV3Binding(),
	} {
		t.Run(name, func(t *testing.T) {
			if name == "v3-missing" {
				b.Connector = ConnectorOrigin{}
			} else {
				b.Connector = ConnectorOrigin{CallID: "call"}
			}
			got, err := NewPrepared(b)
			if got != nil {
				t.Fatal("missing/mixed origin restored")
			}
			expectState(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
		})
	}
}

func TestConnectorV3ExactOriginRequiredForTransitionAndRecovery(t *testing.T) {
	b := connectorV3Binding()
	changes := map[string]func(*Binding){
		"build":                func(b *Binding) { b.Connector.BuildID += "2" },
		"backend":              func(b *Binding) { b.Connector.BackendGeneration += "2" },
		"runtime":              func(b *Binding) { b.Connector.RuntimeID += "2" },
		"connector-generation": func(b *Binding) { b.Connector.ConnectorGeneration++ },
		"session":              func(b *Binding) { b.Connector.SessionID += "2" },
		"task":                 func(b *Binding) { b.Connector.TaskID += "2" },
		"participant":          func(b *Binding) { b.Connector.ParticipantID += "2" },
		"turn":                 func(b *Binding) { b.Connector.TurnID += "2" },
		"call":                 func(b *Binding) { b.Connector.CallID += "2" },
		"epoch":                func(b *Binding) { b.Connector.TaskEpoch++ },
		"generation":           func(b *Binding) { b.Connector.Generation++ },
		"operation":            func(b *Binding) { b.Connector.Operation = EditKind },
	}
	r := Receipt{
		Operation:    WriteKind,
		RelativePath: b.RelativePath,
		Bytes:        12,
		AfterSHA256:  digest("b"),
	}
	failed := Failure{
		Code:   "WORKSPACE_MUTATION_CONFLICT",
		Source: "native-workspace",
	}
	unknown := Failure{
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		Source: "operation-store",
	}
	prepared, err := NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		phase   Phase
		receipt *Receipt
		failure *Failure
	}{
		{Prepared, nil, nil}, {Completed, &r, nil}, {Failed, nil, &failed}, {OutcomeUnknown, nil, &unknown},
	} {
		t.Run(string(v.phase), func(t *testing.T) {
			state, err := Rehydrate(b, v.phase, v.receipt, v.failure)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := prepared.Apply(*state); err != nil {
				t.Fatal("valid transition rejected", err)
			}
			if _, err := state.Apply(state.Clone()); err != nil {
				t.Fatal("exact replay rejected", err)
			}
			recovery, err := state.Recover(b)
			if err != nil {
				t.Fatal(err)
			}
			switch got := recovery.(type) {
			case InterruptedRecovery:
				if v.phase != Prepared || got.Tombstone.Binding() != b || got.Tombstone.Phase() != OutcomeUnknown || *got.Tombstone.Failure() != unknown {
					t.Fatal("prepared recovery changed binding/outcome")
				}
			case CompletedRecovery:
				if v.phase != Completed || got.Receipt != r {
					t.Fatal("completed recovery changed receipt")
				}
			case FailedRecovery:
				if v.failure == nil || got.Failure != *v.failure {
					t.Fatal("refused recovery changed failure")
				}
			default:
				t.Fatalf("unexpected recovery %T", recovery)
			}
			for name, change := range changes {
				t.Run(name, func(t *testing.T) {
					changed := b
					change(&changed)
					other, err := NewPrepared(changed)
					if err != nil {
						t.Fatal(err)
					}
					out, err := state.Apply(*other)
					if out != nil {
						t.Fatal("origin mismatch transitioned")
					}
					expectState(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
					recovered, err := state.Recover(changed)
					if recovered != nil {
						t.Fatal("origin mismatch recovered")
					}
					expectCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
				})
			}
			if state.Phase() != v.phase || state.Binding() != b {
				t.Fatal("pure operation mutated input")
			}
			if v.phase != Prepared {
				out, err := state.Apply(*prepared)
				if out != nil {
					t.Fatal("terminal reopened")
				}
				expectState(t, err, "WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
			}
		})
	}
}

func TestConnectorV3CompletedReceiptMatchesOriginAndTarget(t *testing.T) {
	for _, kind := range []Kind{WriteKind, EditKind} {
		t.Run(string(kind), func(t *testing.T) {
			b := connectorV3Binding()
			b.Connector.Operation = kind
			s, err := NewPrepared(b)
			if err != nil {
				t.Fatal(err)
			}
			r := Receipt{
				Operation:    kind,
				RelativePath: b.RelativePath,
				Bytes:        12,
				AfterSHA256:  digest("b"),
			}
			if kind == EditKind {
				r.Replacements = 1
				r.BeforeSHA256 = hash("a")
			}
			if _, err := s.Complete(r); err != nil {
				t.Fatal("matching receipt rejected", err)
			}
			for _, change := range []func(*Receipt){
				func(r *Receipt) { r.RelativePath = "other.md" },
				func(r *Receipt) {
					if kind == WriteKind {
						r.Operation = EditKind
					} else {
						r.Operation = WriteKind
					}
				},
			} {
				bad := r.Clone()
				change(&bad)
				out, err := s.Complete(bad)
				if out != nil {
					t.Fatal("mismatched receipt completed")
				}
				expectState(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
				out, err = Rehydrate(b, Completed, &bad, nil)
				if out != nil {
					t.Fatal("mismatched receipt restored")
				}
				expectState(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
			}
		})
	}
}

func ownerBinding() Binding {
	return Binding{
		Identity: Identity{
			Scope:       ScopeOwnerSettings,
			OperationID: "operation",
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		ComputerGeneration: 7,
		WorkspaceID:        "work",
		RelativePath:       "README.md",
		RequestDigest:      digest("a"),
	}
}

func TestOwnerIdentityScopeAndForbiddenTaskMixing(t *testing.T) {
	for name, b := range map[string]Binding{
		"task":  binding(),
		"owner": ownerBinding(),
	} {
		t.Run(name, func(t *testing.T) {
			if !ValidIdentity(b.Identity) {
				t.Fatal("valid identity rejected")
			}
			if _, err := NewPrepared(b); err != nil {
				t.Fatal(err)
			}
		})
	}
	cases := map[string]func(*Identity){
		"missing-scope":     func(i *Identity) { i.Scope = "" },
		"task-alias":        func(i *Identity) { i.Scope = "task" },
		"unknown-scope":     func(i *Identity) { i.Scope = "owner" },
		"missing-operation": func(i *Identity) { i.OperationID = "" },
		"missing-owner":     func(i *Identity) { i.OwnerID = "" },
		"missing-profile":   func(i *Identity) { i.ProfileID = "" },
		"missing-computer":  func(i *Identity) { i.ComputerID = "" },
		"session":           func(i *Identity) { i.SessionID = "session" },
		"task":              func(i *Identity) { i.TaskID = "task" },
		"epoch":             func(i *Identity) { i.TaskEpoch = 1 },
		"participant":       func(i *Identity) { i.ParticipantID = "main" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			b := ownerBinding()
			change(&b.Identity)
			if ValidIdentity(b.Identity) {
				t.Fatal("mixed/incomplete identity accepted")
			}
			out, err := NewPrepared(b)
			if out != nil {
				t.Fatal("mixed/incomplete identity restored")
			}
			expectState(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
		})
	}
	for _, change := range []func(*Identity){
		func(i *Identity) { i.Scope = "task" },
		func(i *Identity) { i.Scope = ScopeOwnerSettings },
		func(i *Identity) { i.ProfileID = "profile" },
		func(i *Identity) { i.ComputerID = "computer" },
	} {
		b := binding()
		change(&b.Identity)
		if ValidIdentity(b.Identity) {
			t.Fatal("task identity accepts new fields or explicit scope")
		}
		if _, err := NewPrepared(b); err == nil {
			t.Fatal("mixed task identity restored")
		}
	}
}

func TestOwnerIdentityAndBindingBounds(t *testing.T) {
	fields := map[string]func(*Binding, string){
		"operation": func(b *Binding, v string) { b.Identity.OperationID = v },
		"owner":     func(b *Binding, v string) { b.Identity.OwnerID = v },
		"profile":   func(b *Binding, v string) { b.Identity.ProfileID = v },
		"computer":  func(b *Binding, v string) { b.Identity.ComputerID = v },
		"workspace": func(b *Binding, v string) { b.WorkspaceID = v },
	}
	for name, set := range fields {
		t.Run(name, func(t *testing.T) {
			for _, v := range []string{strings.Repeat("x", 160), strings.Repeat("😀", 80)} {
				b := ownerBinding()
				set(&b, v)
				if _, err := NewPrepared(b); err != nil {
					t.Fatal("UTF-16 limit narrowed", err)
				}
			}
			for _, v := range []string{"", strings.Repeat("x", 161), strings.Repeat("😀", 80) + "x", string([]byte{0xff})} {
				b := ownerBinding()
				set(&b, v)
				out, err := NewPrepared(b)
				if out != nil {
					t.Fatal("invalid identifier restored")
				}
				expectState(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
			}
		})
	}
	for _, generation := range []uint64{0, MaxSafeInteger} {
		b := ownerBinding()
		b.ComputerGeneration = generation
		if _, err := NewPrepared(b); err != nil {
			t.Fatal("valid owner generation rejected", err)
		}
	}
	for _, b := range []Binding{
		{
			Identity:           ownerBinding().Identity,
			ComputerGeneration: MaxSafeInteger + 1,
			WorkspaceID:        "work",
			RequestDigest:      digest("a"),
		},
		{Identity: binding().Identity, ComputerGeneration: 1, WorkspaceID: "work", RequestDigest: digest("a")},
		{Identity: ownerBinding().Identity, WorkspaceID: "work", RequestDigest: "private diagnostic"},
	} {
		out, err := NewPrepared(b)
		if out != nil {
			t.Fatal("invalid binding restored")
		}
		expectState(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
	}
}

func TestOwnerStateAllPhasesRejectRebindingAndReopening(t *testing.T) {
	b := ownerBinding()
	prepared, err := NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	r := receipt()
	failed := Failure{
		Code:   "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
		Source: "authority-store",
	}
	unknown := Failure{
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		Source: "operation-store",
	}
	for _, v := range []struct {
		phase   Phase
		receipt *Receipt
		failure *Failure
	}{{Prepared, nil, nil}, {Completed, &r, nil}, {Failed, nil, &failed}, {OutcomeUnknown, nil, &unknown}} {
		t.Run(string(v.phase), func(t *testing.T) {
			state, err := Rehydrate(b, v.phase, v.receipt, v.failure)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := prepared.Apply(*state); err != nil {
				t.Fatal("prepared transition rejected", err)
			}
			if _, err := state.Apply(state.Clone()); err != nil {
				t.Fatal("idempotent state rejected", err)
			}
			for _, change := range []func(*Binding){
				func(b *Binding) { b.ComputerGeneration++ },
				func(b *Binding) { b.WorkspaceID = "other" },
				func(b *Binding) { b.RequestDigest = digest("c") },
				func(b *Binding) { b.Identity.OperationID = "other" },
				func(b *Binding) { b.Identity.OwnerID = "other" },
				func(b *Binding) { b.Identity.ProfileID = "other" },
				func(b *Binding) { b.Identity.ComputerID = "other" },
				func(b *Binding) { *b = binding() },
			} {
				changed := b
				change(&changed)
				next, err := Rehydrate(changed, v.phase, v.receipt, v.failure)
				if err != nil {
					t.Fatal(err)
				}
				out, err := state.Apply(*next)
				if out != nil {
					t.Fatal("rebound state returned")
				}
				expectState(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
				outcome, err := state.Recover(changed)
				if outcome != nil {
					t.Fatal("changed binding recovered")
				}
				expectCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
			}
			if v.phase != Prepared {
				_, err := state.Apply(*prepared)
				expectState(t, err, "WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
			}
			if state.Binding() != b || state.Phase() != v.phase {
				t.Fatal("pure transition/recovery mutated input")
			}
		})
	}
}

func TestOwnerPreparedRecoveryRetainsBindingWithoutExecution(t *testing.T) {
	b := ownerBinding()
	s, err := NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Recover(b)
	if err != nil {
		t.Fatal(err)
	}
	interrupted, ok := got.(InterruptedRecovery)
	if !ok || interrupted.Tombstone.Binding() != b || interrupted.Tombstone.Phase() != OutcomeUnknown {
		t.Fatal("owner preparation became an execution permit or lost binding")
	}
	got, err = interrupted.Tombstone.Recover(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.(FailedRecovery); !ok {
		t.Fatal("unknown recovered as execution")
	}
}

func TestOwnerTargetIsRequiredBoundedAndCannotChange(t *testing.T) {
	b := ownerBinding()
	for _, path := range []string{"", ".", "../escape", "/absolute", "a//b", strings.Repeat("x", 4097), "bad\x00name"} {
		x := b
		x.RelativePath = path
		if _, err := NewPrepared(x); err == nil {
			t.Fatal("invalid owner target accepted")
		}
	}
	task := binding()
	task.RelativePath = "file"
	if _, err := NewPrepared(task); err == nil {
		t.Fatal("task v1 acquired owner target")
	}
	prepared, _ := NewPrepared(b)
	other := b
	other.RelativePath = "other.md"
	next, _ := NewPrepared(other)
	if _, err := prepared.Apply(*next); err == nil {
		t.Fatal("owner target rebound")
	}
	wrong := receipt()
	wrong.RelativePath = "other.md"
	if _, err := prepared.Complete(wrong); err == nil {
		t.Fatal("completed a different target")
	}
}
