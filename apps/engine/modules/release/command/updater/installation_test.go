//go:build darwin || linux

package updater

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	domain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/pkg/profile"
)

func TestInstallationSpendsInvalidLaunch(t *testing.T) {
	deps := BindInstallation(InstallationPorts{
		BuildID: strings.Repeat("a", 64),
		Decode: func([]byte, string) (domain.Installation, error) {
			t.Fatal("decoded invalid launch")
			return domain.Installation{}, nil
		},
		Apply: func(context.Context, profile.Binding, domain.Installation, InstallationFiles) (*delivery.ApplyResult, error) {
			t.Fatal("applied invalid launch")
			return nil, nil
		},
	})
	command := NewInstallation(deps)
	if command.Name != "apply-closed-release" {
		t.Fatal(command.Name)
	}
	alias := NewInstallation(deps)
	var out output
	if code := command.Run([]string{"--allow"}, untouched{t}, &out, io.Discard); code != 2 {
		t.Fatal(code)
	}
	if code := alias.Run(nil, untouched{t}, &out, io.Discard); code != exitUnknown || out.Len() != 0 {
		t.Fatal(code, out.String())
	}
}

func TestVacantInstallationCannotReopenAfterEarlyRefusal(t *testing.T) {
	deps := VacantInstallation(strings.Repeat("a", 64), nil, nil)
	copy := deps
	first, second := NewInstallation(deps), NewInstallation(copy)
	var out output
	if first.Run(nil, untouched{t}, &out, io.Discard) != 2 {
		t.Fatal("invalid command unexpectedly accepted")
	}
	if second.Run(nil, untouched{t}, &out, io.Discard) != exitUnknown || out.Len() != 0 {
		t.Fatal("another wrapper entered after refusal")
	}
	empty := NewInstallation(InstallationDependencies{})
	if empty.Name != InstallationName || empty.Run(nil, untouched{t}, &out, io.Discard) != 2 {
		t.Fatal("invalid deferred lookup")
	}
}

type shortReply struct{ writes int }

func (w *shortReply) Write(line []byte) (int, error) { w.writes++; return len(line) - 1, nil }

func TestInstallationOnlyOneCompleteReply(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out shortReply
	reply := map[string]string{"operationId": testID}
	large := map[string]string{"profileDigest": strings.Repeat("d", 512)}
	if code := confirmInstallation(ctx, &out, large); code != exitUnknown || out.writes != 0 {
		t.Fatal(code, out.writes)
	}
	if code := confirmInstallation(ctx, &out, reply); code != exitUnknown || out.writes != 1 {
		t.Fatal(code, out.writes)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if code := confirmInstallation(ctx, writer, reply); code != exitUnknown {
		t.Fatal(code)
	}
	cancel()
	if code := confirmInstallation(ctx, &out, reply); code != exitUnknown || out.writes != 1 {
		t.Fatal(code, out.writes)
	}
}

// No real Computer, profile or installation. An occupied lifetime is the
// first and only observation, never a reason to run another owner.
func TestVacantInstallationSpendsBeforeBinding(t *testing.T) {
	b := profile.Binding{ProfileID: "p", Root: "/fixture/go-core", Device: 3, Inode: 4}
	source := release.Build{Version: "0.1.0-owner.beta.1", BuildID: strings.Repeat("1", 64), Digest: strings.Repeat("2", 64)}
	target := release.Build{Version: "0.2.0-owner.beta.1", BuildID: strings.Repeat("3", 64), Digest: strings.Repeat("4", 64)}
	request := domain.Installation{
		Source: source, Target: target, ArchivePath: "/fixture/archive", RecoveryID: strings.Repeat("a", 32),
		ProfileMarkerSHA256: strings.Repeat("5", 64), Manifest: []byte("original"),
	}
	for _, fault := range []string{"busy", "account", "canceled", "missing recovery", "missing marker", "invalid marker", "unknown"} {
		t.Run(fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			i := request
			i.Manifest = append([]byte(nil), request.Manifest...)
			binds, claims := 0, 0
			var entry InstallationDependencies
			entry = VacantInstallation(target.BuildID, nil, func(active context.Context, binding profile.Binding, got domain.Installation, files InstallationFiles) (delivery.Installation, error) {
				binds++
				if active != ctx || b != binding || got.Source != source || got.Target != target || got.RecoveryID != i.RecoveryID ||
					got.ProfileMarkerSHA256 != request.ProfileMarkerSHA256 || binds != 1 {
					t.Fatal("request changed or routed twice")
				}
				alias := entry
				if result, err := alias.ports.Apply(ctx, b, i, files); result != nil || err == nil {
					t.Fatal("reentered while binding")
				}
				if fault == "account" {
					return delivery.Installation{}, os.ErrInvalid
				}
				got.Manifest[0] = 'x'
				return delivery.Installation{WithOwner: func(_ context.Context, before release.Build, path string, raw []byte, _ func(context.Context, delivery.LocalUpdate) error) error {
					claims++
					if before != source || path != i.ArchivePath || string(raw) != "original" {
						t.Fatal("crossed selection")
					}
					if fault == "unknown" {
						return nil
					}
					return os.ErrExist
				}}, nil
			})
			if fault == "canceled" {
				cancel()
			}
			switch fault {
			case "missing marker":
				i.ProfileMarkerSHA256 = ""
			case "invalid marker":
				i.ProfileMarkerSHA256 = strings.Repeat("F", 64)
			case "missing recovery":
				i.RecoveryID = ""
			}
			if got, err := entry.ports.Apply(ctx, b, i, InstallationFiles{}); got != nil || err == nil {
				t.Fatal("unconfirmed installation")
			}
			if got, err := entry.ports.Apply(t.Context(), b, request, InstallationFiles{}); got != nil || err == nil {
				t.Fatal("replay")
			}
			wantBinds, wantClaims := 1, 1
			switch fault {
			case "canceled", "missing recovery", "missing marker", "invalid marker":
				wantBinds, wantClaims = 0, 0
			}
			if fault == "account" {
				wantClaims = 0
			}
			if binds != wantBinds || claims != wantClaims {
				t.Fatal(binds, claims)
			}
		})
	}
}
