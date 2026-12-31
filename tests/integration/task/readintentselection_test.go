package task_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	"github.com/legrch/farol/tests/support/readintent"
)

func resolveReadSelectionFixture(t *testing.T, s *ComputerIngress, a intent.Receipt) readResolved {
	t.Helper()
	got, err := s.resolveRead(context.Background(), "resolve-original-selection", readintent.Model(a))
	expected := readIntentPromotion(a)
	if err != nil || got == nil || got.Admission != a || got.Selection != expected.Selection || got.Resolution != expected.Resolution || got.Required != expected.Required {
		t.Fatal("resolve", got, err)
	}
	return *got
}

func TestReadIntentSelectionRequiresApprovalAndCannotBeInventedByPromotion(t *testing.T) {
	f, s, a := readIntentUnapprovedFixture(t)
	entries, claims := len(f.records.entries), operationClaims(s)
	if out, err := s.resolveRead(context.Background(), "unapproved-selection", readintent.Model(a)); err == nil || out != nil {
		t.Fatal("unapproved resolved", out, err)
	}
	if operationClaims(s) != claims || len(f.records.entries) != entries {
		t.Fatal("unapproved selection changed owner")
	}
	approveReadAccountFixture(t, s, a)
	entries, claims = len(f.records.entries), operationClaims(s)
	if out, err := s.promoteRead(context.Background(), "invented-selection", readIntentPromotion(a)); err == nil || out != nil {
		t.Fatal("unowned selection promoted", out, err)
	}
	if operationClaims(s) != claims || len(f.records.entries) != entries || f.physical.sends != 0 {
		t.Fatal("missing capture performed effect")
	}
}

func TestReadIntentSelectionKnownRefusalAllowsExactWithdrawal(t *testing.T) {
	f, s, a := readIntentUnapprovedFixture(t)
	approveReadAccountFixture(t, s, a)
	in := readintent.Model(a)
	unsupported := "high"
	in.Requested.Effort = nil
	in.Policy.Harnesses[0].Models[0].DefaultEffort = &unsupported
	ctx := context.Background()
	if out, err := s.resolveRead(ctx, "unsupported-model-effort", in); err == nil || out != nil {
		t.Fatal("unsupported model effort resolved", out, err)
	}
	got, err := s.withdrawRead(ctx, "discard-refused-selection", readWithdrawal{Admission: a})
	if err != nil || got == nil || got.Admission != a || f.physical.sends != 0 || f.count("cancel") != 1 || f.count("acknowledge") != 1 {
		t.Fatal("exact refusal withdrawal", got, err)
	}
	if out, err := s.resolveRead(ctx, "late-retry", readintent.Model(a)); err == nil || out != nil || f.physical.sends != 0 {
		t.Fatal("withdrawn selection was revived", out, err)
	}
}

func TestReadIntentSelectionPinsDetachedPolicyAndExactReplay(t *testing.T) {
	f, s, a := readIntentUnapprovedFixture(t)
	approveReadAccountFixture(t, s, a)
	in := readintent.Model(a)
	before := len(f.records.entries)
	got, err := s.resolveRead(context.Background(), "resolve-once", in)
	if err != nil || got == nil {
		t.Fatal(got, err)
	}
	want := *got
	claims := operationClaims(s)
	got.Selection.ModelId = "changed-by-caller"
	in.Policy.Harnesses[0].Models[0].Model = "new-config-model"
	in.Profiles[0].ModelId = "new-profile"
	if _, err = s.resolveRead(context.Background(), "changed-config", in); err == nil {
		t.Fatal("silently re-resolved configuration")
	}
	replay, err := s.resolveRead(context.Background(), "duplicate-ui-request", readintent.Model(a))
	if err != nil || replay == nil || *replay != want || operationClaims(s) != claims || len(f.records.entries) != before || f.physical.sends != 0 {
		t.Fatal("capture not exact/detached", replay, err)
	}
	h, err := s.promoteRead(context.Background(), "first-send", readIntentPromotion(a))
	if err != nil || h == nil {
		t.Fatal(h, err)
	}
	pinned, err := s.resolveRead(context.Background(), "after-promotion", readintent.Model(a))
	if err != nil || *pinned != want {
		t.Fatal("promotion changed pinned model")
	}
	if _, err = s.resolveRead(context.Background(), "queued-config-change", in); err == nil || f.physical.sends != 0 {
		t.Fatal("queued selection changed")
	}
}

func TestReadIntentSelectionRefusesCrossedPromotion(t *testing.T) {
	for _, variant := range []string{"account", "model", "effort", "mode", "required", "digest", "translation", "requested"} {
		t.Run(variant, func(t *testing.T) {
			f, s, a := readIntentFixture(t)
			in := readIntentPromotion(a)
			switch variant {
			case "account":
				in.Selection.AccountId = "another"
			case "model":
				in.Selection.ModelId = "another"
			case "effort":
				in.Selection.Effort = "high"
			case "mode":
				in.Selection.Mode = "pro"
			case "required":
				in.Required.Effort = false
			case "digest":
				in.Resolution.ConfigSHA256 = string(make([]byte, 64))
			case "translation":
				in.Resolution.TranslationId = "another"
			case "requested":
				in.Resolution.RequestedEffort = "high"
			}
			entries, claims := len(f.records.entries), operationClaims(s)
			if out, err := s.promoteRead(context.Background(), "crossed-promotion", in); err == nil || out != nil || len(f.records.entries) != entries || operationClaims(s) != claims || f.physical.sends != 0 {
				t.Fatal("crossed selection reached lifecycle", out, err)
			}
		})
	}
}

func TestReadIntentSelectionRefusesInvalidPolicyBeforeClaim(t *testing.T) {
	for _, variant := range []string{"duplicate-harness", "duplicate-model", "unsupported-runtime", "duplicate-profile", "unsupported-effort", "wrong-mode", "connector", "owner", "task", "withdrawn", "authority", "cancelled"} {
		t.Run(variant, func(t *testing.T) {
			f, s, a := readIntentUnapprovedFixture(t)
			approveReadAccountFixture(t, s, a)
			in := readintent.Model(a)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch variant {
			case "duplicate-harness":
				in.Policy.Harnesses = append(in.Policy.Harnesses, in.Policy.Harnesses[0])
			case "duplicate-model":
				h := &in.Policy.Harnesses[0]
				h.Models = append(h.Models, h.Models[0])
			case "unsupported-runtime":
				in.Policy.Harnesses[0].Models[0].Model = "unsupported"
			case "duplicate-profile":
				in.Profiles = append(in.Profiles, in.Profiles[0])
			case "unsupported-effort":
				*in.Requested.Effort = "ultra"
			case "wrong-mode":
				*in.Requested.Mode = "pro"
			case "connector":
				in.Profiles[0].Required.Connector = true
			case "owner":
				in.Admission.OwnerID = "crossed"
			case "task":
				in.Admission.TaskID = "crossed"
			case "withdrawn":
				if _, err := s.withdrawRead(ctx, "withdraw", readWithdrawal{Admission: a}); err != nil {
					t.Fatal(err)
				}
			case "authority":
				if _, err := s.Deactivate(ctx, "withdraw-authority"); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			entries, claims := len(f.records.entries), operationClaims(s)
			if out, err := s.resolveRead(ctx, "invalid-selection", in); err == nil || out != nil || len(f.records.entries) != entries || operationClaims(s) != claims || f.physical.sends != 0 {
				t.Fatal("invalid selection had effects", out, err)
			}
			got, err := s.resolveRead(context.Background(), "selection-after-refusal", readintent.Model(a))
			if variant == "withdrawn" || variant == "authority" {
				if err == nil || got != nil {
					t.Fatal("withdrawn preview was resolved", got, err)
				}
			} else if err != nil || got == nil || got.Admission != a || got.Selection != readIntentPromotion(a).Selection {
				t.Fatal("refusal left the preview unresolvable", got, err)
			}
		})
	}
}

func TestReadIntentSelectionRefusalIsClassified(t *testing.T) {
	f, s, a := readIntentUnapprovedFixture(t)
	approveReadAccountFixture(t, s, a)
	in := readintent.Model(a)
	in.Profiles[0].RuntimeModel = "unsupported"
	got, err := s.resolveRead(context.Background(), "unsupported-selection", in)
	out, mapped := readAccountOutcome(err)
	if got != nil || mapped != nil || out.Status != "refused" || out.Code != "CHAT_MODEL_PROFILE_UNSUPPORTED" || f.physical.sends != 0 {
		t.Fatal(got, out, mapped)
	}
}

// Keep the expected bytes independent from resolver internals. The canonical
// policy hash above is also exercised by the chat.readonly journeys.
func TestReadSelectionFixtureHasFullProof(t *testing.T) {
	f, s, a := readIntentFixture(t)
	c, err := s.resolveRead(context.Background(), "fixture-proof", readintent.Model(a))
	if err != nil {
		t.Fatal(err)
	}
	want := readIntentPromotion(a)
	if !reflect.DeepEqual(c.Selection, want.Selection) || c.Resolution.ConfigSHA256 == "" || f.physical.sends != 0 {
		t.Fatal("fixture lacks selection proof")
	}
}
