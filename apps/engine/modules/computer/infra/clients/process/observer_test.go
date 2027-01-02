package process

import (
	"reflect"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestObserverOpensOverTheSealsWorkspace(t *testing.T) {
	seal := process.Seal{
		WorkspaceID: "work",
		Root:        "/work",
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "2",
		},
	}
	observe := NewObserver()
	out, err := observe.Observe(seal)
	if err != nil {
		t.Fatal(err)
	}
	got := out.(*WorkspaceObservation).selected
	if got != (clientport.ObservedWorkspace{
		WorkspaceID: "work",
		Root:        "/work",
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "2",
		},
	}) {
		t.Fatal(got)
	}
	seal.Root = ""
	_, want := NewObservationWorkspace(clientport.ObservedWorkspace{
		WorkspaceID:  seal.WorkspaceID,
		Root:         seal.Root,
		RootIdentity: seal.RootIdentity,
	})
	if _, err := observe.Observe(seal); want == nil || !reflect.DeepEqual(err, want) {
		t.Fatal("observer lost the refusal", err, want)
	}
}
