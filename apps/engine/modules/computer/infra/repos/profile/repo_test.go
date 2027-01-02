//go:build darwin || linux

package profile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/profile"
	nativeprofile "github.com/legrch/farol/pkg/profile"
)

// The repo answers what the kit answers, and passes its failures as they are.
func TestRepoOpensTheProfileOfAStateDirectory(t *testing.T) {
	// The shared sticky /tmp is not a parent the profile policy accepts.
	parent, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "..", "..", "..", "_output", "tmp"))
	if err == nil {
		err = os.MkdirAll(parent, 0o700)
	}
	var state string
	if err == nil {
		state, err = os.MkdirTemp(parent, "profile-")
	}
	if err == nil {
		t.Cleanup(func() { _ = os.RemoveAll(state) })
		state, err = filepath.EvalSymlinks(state)
	}
	if err != nil {
		t.Fatal(err)
	}
	r := Repo{}
	computer := r.NewID()
	if !r.ValidNewID(computer) || r.ValidNewID("computer") || r.ReadComputer(state) != "" || r.RefuseNewerProfile(state) != nil || r.AdmitHome(state) != nil {
		t.Fatal(computer)
	}
	opened, err := r.OpenProfile(repoport.OpenProfileParams{
		Directory:  state,
		ComputerID: computer,
	})
	if err != nil || !opened.Create || !opened.Mutations || r.ReadComputer(state) != computer {
		t.Fatal(opened, err)
	}
	want, err := nativeprofile.Open(state, computer)
	if err != nil || opened.Binding != binding(want.Binding) {
		t.Fatal(opened.Binding, err)
	}
	var failure *nativeprofile.Failure
	refused, err := r.OpenProfile(repoport.OpenProfileParams{
		Directory:  state,
		ComputerID: r.NewID(),
	})
	if !errors.As(err, &failure) || failure.Code != nativeprofile.Storage || refused.Binding != (profile.Binding{}) {
		t.Fatal(refused, err)
	}
	if err := r.AdmitHome(filepath.Join(state, "absent")); !errors.Is(err, nativeprofile.PathRefused) {
		t.Fatal(err)
	}
}

func TestBindingKeepsEveryField(t *testing.T) {
	got := binding(nativeprofile.Binding{
		ProfileID: "p",
		Root:      "/r",
		Device:    1,
		Inode:     2,
	})
	if got != (profile.Binding{
		ProfileID: "p",
		Root:      "/r",
		Device:    1,
		Inode:     2,
	}) {
		t.Fatalf("%+v", got)
	}
}
