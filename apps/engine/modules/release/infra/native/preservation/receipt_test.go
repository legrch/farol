//go:build darwin || linux

package preservation

import (
	"errors"
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

func TestReceiptEncoding(t *testing.T) {
	a := strings.Repeat("a", 64)
	b := strings.Repeat("b", 64)
	c := strings.Repeat("c", 64)
	d := strings.Repeat("d", 64)
	source := release.Build{Digest: a, Version: "1.2.3-beta.1", BuildID: b}
	proof := updater.Closure{Desktop: release.HelperSelfIdentity{PID: 42, ProcessStart: "start <&>"}, Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "2026-12-27T03:00:00.000Z", LastQuitSHA256: c, StateIdentity: release.HelperIdentity{Device: "0", Inode: "123"}}, MarkerAbsent: true, Drained: true, ProcessGone: true}
	got, err := receipt(source, proof, d)
	want := `{"schema":"farol.closed-installed-pair-preservation/1","source":{"digest":"` + a + `","version":"1.2.3-beta.1","buildId":"` + b + `"},"predecessor":{"pid":42,"processStart":"start <&>","startedAt":"2026-12-27T03:00:00.000Z","quitDigest":"` + c + `","stateIdentity":{"device":"0","inode":"123"}},"profileDigest":"` + d + `","appDigest":"` + a + `","app":"Farol.app","profile":"profile"}` + "\n"
	if err != nil || string(got) != want {
		t.Fatalf("got %q, err %v", got, err)
	}
}

func TestReceiptRejectsInvalidInputs(t *testing.T) {
	digest := strings.Repeat("a", 64)
	source := release.Build{Digest: digest, Version: "1.2.3", BuildID: digest}
	proof := updater.Closure{Desktop: release.HelperSelfIdentity{PID: 42, ProcessStart: "start"}, Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "2026-12-27T03:00:00.000Z", LastQuitSHA256: digest, StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}, MarkerAbsent: true, Drained: true, ProcessGone: true}
	tests := map[string]func(*release.Build, *updater.Closure, *string){
		"unconfirmed":      func(_ *release.Build, p *updater.Closure, _ *string) { p.Drained = false },
		"version":          func(s *release.Build, _ *updater.Closure, _ *string) { s.Version = "bad" },
		"build digest":     func(s *release.Build, _ *updater.Closure, _ *string) { s.BuildID = strings.Repeat("A", 64) },
		"profile digest":   func(_ *release.Build, _ *updater.Closure, d *string) { *d = "bad" },
		"quit digest":      func(_ *release.Build, p *updater.Closure, _ *string) { p.Receipt.LastQuitSHA256 = "bad" },
		"unsafe pid":       func(_ *release.Build, p *updater.Closure, _ *string) { p.Desktop.PID = 9007199254740992 },
		"start whitespace": func(_ *release.Build, p *updater.Closure, _ *string) { p.Desktop.ProcessStart = " start" },
		"start control":    func(_ *release.Build, p *updater.Closure, _ *string) { p.Desktop.ProcessStart = "a\nb" },
		"invalid time": func(_ *release.Build, p *updater.Closure, _ *string) {
			p.Receipt.StartedAt = "2026-02-30T00:00:00.000Z"
		},
		"noncanonical time": func(_ *release.Build, p *updater.Closure, _ *string) { p.Receipt.StartedAt = "2026-12-27T03:00:00Z" },
		"device":            func(_ *release.Build, p *updater.Closure, _ *string) { p.Receipt.StateIdentity.Device = "01" },
		"inode":             func(_ *release.Build, p *updater.Closure, _ *string) { p.Receipt.StateIdentity.Inode = "0" },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			s, p, d := source, proof, digest
			mutate(&s, &p, &d)
			got, err := receipt(s, p, d)
			if !errors.Is(err, errInventory) || got != nil {
				t.Fatalf("got %q, err %v", got, err)
			}
		})
	}
}
