package process

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type observedFake struct {
	client.ObservationWorkspace
	original client.ObservedWorkspace
}

func TestObserverOpensOverTheSealsWorkspace(t *testing.T) {
	refusal := errors.New("unobservable")
	observe := ObserveOver(func(original client.ObservedWorkspace) (*observedFake, error) {
		return &observedFake{original: original}, refusal
	})
	out, err := observe(processdomain.Seal{WorkspaceID: "work", Root: "/work", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}})
	got := out.(*observedFake).original
	if err != refusal || got.WorkspaceID != "work" || got.Root != "/work" || got.RootIdentity != (authority.RootIdentity{Device: "1", Inode: "2"}) {
		t.Fatal(got, err)
	}
}
