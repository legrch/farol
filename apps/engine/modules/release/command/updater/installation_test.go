//go:build darwin || linux

package updater

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	domain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/pkg/profile"
)

func TestInstallationSpendsInvalidLaunch(t *testing.T) {
	command := NewInstallation(InstallationDependencies{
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
	if command.Name != "apply-closed-release" {
		t.Fatal(command.Name)
	}
	alias := command
	var out output
	if code := command.Run([]string{"--allow"}, untouched{t}, &out, io.Discard); code != 2 {
		t.Fatal(code)
	}
	if code := alias.Run(nil, untouched{t}, &out, io.Discard); code != exitUnknown || out.Len() != 0 {
		t.Fatal(code, out.String())
	}
}

type shortReply struct{ writes int }

func (w *shortReply) Write(line []byte) (int, error) { w.writes++; return len(line) - 1, nil }

func TestInstallationOnlyOneCompleteReply(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out shortReply
	if code := confirmInstallation(ctx, &out, testID, domain.Installation{}); code != exitUnknown || out.writes != 1 {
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
	if code := confirmInstallation(ctx, writer, testID, domain.Installation{}); code != exitUnknown {
		t.Fatal(code)
	}
	cancel()
	if code := confirmInstallation(ctx, &out, testID, domain.Installation{}); code != exitUnknown || out.writes != 1 {
		t.Fatal(code, out.writes)
	}
}
