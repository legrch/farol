package delivery

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestVerifyOpensAKeptArchiveWhereItLies(t *testing.T) {
	for id, folder := range map[string]string{name: "/download-" + name, "": ""} {
		m := newMachine()
		s := m.service()
		command := VerifyCommand{Root: root, ID: id, Handle: "handle", Manifest: release}
		got, err := s.Verify(t.Context(), command)
		if err != nil || got.App != "/unpacked/Farol.app" {
			t.Fatal(got, err)
		}
		// One package is unpacked at a time.
		_, err = s.Verify(t.Context(), command)
		fails(t, err, delivery.PackageRefused, false)
		if _, err := s.Discard(t.Context(), DiscardCommand{Handle: "handle"}); err != nil {
			t.Fatal(err)
		}
		m.took(t, "select", "open "+folder, "remove package")
	}
}

func TestARefusedPackageKeepsItsWords(t *testing.T) {
	m := newMachine()
	m.fails["open "] = &download.Failure{Refusal: selection.PackageMismatch, Reason: download.ReasonVerify, Unknown: true}
	_, err := m.service().Verify(t.Context(), VerifyCommand{Root: root})
	var failure *delivery.Failure
	if !errors.As(err, &failure) || *failure != (delivery.Failure{Code: delivery.PackageRefused, Reason: string(download.ReasonVerify), Unknown: true}) {
		t.Fatalf("%+v", err)
	}
}

func TestReclaimNamesTheArchive(t *testing.T) {
	m := newMachine()
	command := ReclaimCommand{Root: root, ID: name, Handle: "handle", Manifest: release}
	if _, err := m.service().Reclaim(t.Context(), command); err != nil {
		t.Fatal(err)
	}
	m.took(t, "give up "+at+" handle")
	m.fails["give up "+at+" handle"] = &download.Failure{Refusal: selection.PackageMismatch, Unknown: true}
	_, err := m.service().Reclaim(t.Context(), command)
	fails(t, err, delivery.PackageRefused, true)
}
