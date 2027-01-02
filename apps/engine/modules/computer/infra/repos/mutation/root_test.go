package mutation

import (
	"context"
	"github.com/legrch/farol/pkg/profile"
	"testing"
)

func TestNewRefusesAnUnboundRootBeforeOpeningStorage(t *testing.T) {
	good := Root{
		Path:   "/bound/root",
		Device: 1,
		Inode:  2,
	}
	if !validRoot(good) {
		t.Fatal("canonical bound root refused")
	}
	for name, change := range map[string]func(*Root){
		"relative":  func(r *Root) { r.Path = "bound" },
		"slash":     func(r *Root) { r.Path = "/" },
		"unclean":   func(r *Root) { r.Path = "/bound/../root" },
		"control":   func(r *Root) { r.Path = "/bound\nroot" },
		"no device": func(r *Root) { r.Device = 0 },
		"no inode":  func(r *Root) { r.Inode = 0 },
	} {
		root := good
		change(&root)
		if validRoot(root) {
			t.Error(name, "accepted")
		}
		if repository, err := New(context.Background(), root); repository != nil || err == nil {
			t.Error(name, "opened")
		}
	}
}

func TestRootOfNamesEveryFieldOfTheComputerRoot(t *testing.T) {
	root := RootOf(profile.Root{
		Path:      "/computer",
		ProfileID: "profile",
		Device:    41,
		Inode:     43,
		OwnerUID:  507,
	})
	if root != (Root{
		Path:     "/computer",
		Device:   41,
		Inode:    43,
		OwnerUID: 507,
	}) {
		t.Fatalf("computer root = %+v", root)
	}
}
