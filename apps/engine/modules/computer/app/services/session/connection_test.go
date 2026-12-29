package session

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
)

type checkSessions struct {
	err         error
	got         []any
	unconfirmed bool
}

func (s *checkSessions) CurrentCheck(_ context.Context, q CurrentCheckQuery) (*CurrentCheckResult, error) {
	s.got = append(s.got, q)
	if s.err != nil {
		return nil, s.err
	}
	if s.unconfirmed {
		return &CurrentCheckResult{ChallengeDigest: "challenge", ProofUnconfirmed: true}, nil
	}
	return &CurrentCheckResult{Binding: slotBinding, ComputerGeneration: "computer-generation",
		ChallengeDigest: "challenge", ProofCurrent: true, ProofDigest: "proof", ProofWorkspaceID: "workspace"}, nil
}
func (s *checkSessions) ArmCheck(_ context.Context, cmd ArmCheckCommand) (*ArmCheckResult, error) {
	s.got = append(s.got, cmd)
	return &ArmCheckResult{}, s.err
}
func (s *checkSessions) RecordCheckSend(_ context.Context, cmd RecordCheckSendCommand) (*RecordCheckSendResult, error) {
	s.got = append(s.got, cmd)
	return &RecordCheckSendResult{}, s.err
}
func (s *checkSessions) ConfirmCheck(_ context.Context, q ConfirmCheckQuery) (*ConfirmCheckResult, error) {
	s.got = append(s.got, q)
	if s.err != nil {
		return nil, s.err
	}
	return &ConfirmCheckResult{Digest: "receipt"}, nil
}
func (s *checkSessions) RetireCheck(_ context.Context, cmd RetireCheckCommand) (*RetireCheckResult, error) {
	s.got = append(s.got, cmd)
	return &RetireCheckResult{}, s.err
}

// Every argument of a check operation reaches the session unchanged, the
// observation keeps every field, and a refusal carries no value.
func TestChecksMapTheSessionsConnectionCheck(t *testing.T) {
	ctx := context.Background()
	sessions := &checkSessions{}
	checks := Checks{Sessions: sessions}
	scope := check.Scope{Mode: "mode", ScopeDigest: "scope"}
	binding, err := checks.CurrentConnectionCheck(ctx)
	want := client.ConnectionCheckBinding{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime",
		ConnectorGeneration: slotBinding.ConnectorGeneration, ComputerGeneration: "computer-generation", ChallengeDigest: "challenge",
		ProofDigest: "proof", ProofWorkspaceID: "workspace", ProofCurrent: true}
	if err != nil || binding != want {
		t.Fatal(binding, err)
	}
	for _, step := range []func() error{
		func() error { return checks.ArmOriginalStatusCheck(ctx, "parent", "check", scope) },
		func() error { return checks.RecordOriginalStatusSend(ctx, "parent", scope) },
		func() error { return checks.RetireOriginalConnectionCheck(ctx, "parent", scope) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	if digest, err := checks.ConfirmOriginalConnectionCheck(ctx, "parent", scope); err != nil || digest != "receipt" {
		t.Fatal(digest, err)
	}
	if got := sessions.got[1:]; !reflect.DeepEqual(got, []any{
		ArmCheckCommand{ParentID: "parent", CheckID: "check", Scope: scope},
		RecordCheckSendCommand{ParentID: "parent", Scope: scope},
		RetireCheckCommand{ParentID: "parent", Scope: scope},
		ConfirmCheckQuery{ParentID: "parent", Scope: scope},
	}) {
		t.Fatal(got)
	}
	sessions.unconfirmed = true
	if got, err := checks.CurrentConnectionCheck(ctx); err != nil || got != (client.ConnectionCheckBinding{ChallengeDigest: "challenge", ProofUnconfirmed: true}) {
		t.Fatal(got, err)
	}
	sessions.err = errors.New("refused")
	if got, err := checks.CurrentConnectionCheck(ctx); !errors.Is(err, sessions.err) || got != (client.ConnectionCheckBinding{}) {
		t.Fatal(got, err)
	}
	if digest, err := checks.ConfirmOriginalConnectionCheck(ctx, "parent", scope); !errors.Is(err, sessions.err) || digest != "" {
		t.Fatal(digest, err)
	}
	for _, step := range []func() error{
		func() error { return checks.ArmOriginalStatusCheck(ctx, "parent", "check", scope) },
		func() error { return checks.RecordOriginalStatusSend(ctx, "parent", scope) },
		func() error { return checks.RetireOriginalConnectionCheck(ctx, "parent", scope) },
	} {
		if err := step(); !errors.Is(err, sessions.err) {
			t.Fatal(err)
		}
	}
}
