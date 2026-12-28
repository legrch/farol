package image

import (
	"context"
	"errors"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/release/app/services/image"
)

type verified struct {
	err   error
	asked app.VerifyCommand
}

func (v *verified) Verify(_ context.Context, command app.VerifyCommand) (*app.VerifyResult, error) {
	v.asked = command
	return &app.VerifyResult{}, v.err
}

func TestTheContractPassesTheQuestionAndKeepsTheRefusal(t *testing.T) {
	ctx, request := context.Background(), VerifyRequest{Path: "/app", TreeSHA256: "sum"}
	held := &verified{}
	if _, err := New(held).Verify(ctx, request); err != nil {
		t.Fatal(err)
	}
	if held.asked != (app.VerifyCommand{Path: "/app", TreeSHA256: "sum"}) {
		t.Fatal(held.asked)
	}
	for name, contract := range map[string]*Contract{
		"none": nil, "no service": New(nil), "a nil service": New((*app.Service)(nil)),
		"a refusal": New(&verified{err: errors.New("synthetic")}),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := contract.Verify(ctx, request); !errors.Is(err, ErrUnverified) {
				t.Fatal(err)
			}
		})
	}
}
