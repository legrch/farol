package install

import (
	"context"
	"os/exec"
	"path/filepath"

	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
)

// Signatures verifies the bundle's backend strictly and its Electron runtime
// strictly without resources, in that order.
func (Files) Signatures(ctx context.Context, app string) error { return verifySignatures(ctx, app) }

func verifySignatures(ctx context.Context, app string) error {
	for _, args := range signatureChecks(app) {
		if exec.CommandContext(ctx, "/usr/bin/codesign", args...).Run() != nil {
			return installdomain.New(installdomain.SignatureInvalid)
		}
	}
	return nil
}

// signatureChecks are the codesign arguments of each check.
func signatureChecks(app string) [][]string {
	var checks [][]string
	for _, tc := range []struct {
		path   string
		ignore bool
	}{
		{filepath.Join(app, "Contents", "Resources", "app", "farol-backend"), false},
		{filepath.Join(app, "Contents", "Frameworks", "Electron Runtime.app", "Contents", "MacOS", "Electron"), true},
	} {
		args := []string{"--verify", "--strict"}
		if tc.ignore {
			args = append(args, "--ignore-resources")
		}
		checks = append(checks, append(args, tc.path))
	}
	return checks
}
