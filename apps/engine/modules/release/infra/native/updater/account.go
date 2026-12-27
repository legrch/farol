//go:build darwin || linux

package updater

import (
	"context"
	"os"
	"os/user"
	"runtime"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"github.com/legrch/farol/pkg/profile"
)

// LegacyPackageLoan fixes the supervised installation site from the OS account.
// The invocation owner retains the borrowed files and checks physical custody.
func LegacyPackageLoan(ctx context.Context, files PackageFiles) (PackageLoan, error) {
	if runtime.GOOS != "darwin" {
		return PackageLoan{}, fail(false)
	}
	return legacyPackageLoan(ctx, files, os.Getuid(), os.Geteuid(), user.LookupId)
}

func legacyPackageLoan(ctx context.Context, files PackageFiles, uid, effective int, lookup func(string) (*user.User, error)) (PackageLoan, error) {
	if ctx == nil || uid <= 0 || uid != effective || files.Home != "" || files.Location != "" ||
		!profile.ValidBinding(files.Binding) || !updater.ID(files.RecoveryID) ||
		files.Selection == "" || len(files.Selection) > input.MaxPackageSelection ||
		files.Private == nil || files.Recovery == nil || files.Application == nil || files.Metadata == nil {
		return PackageLoan{}, fail(false)
	}
	if err := ctx.Err(); err != nil {
		return PackageLoan{}, fail(false, err)
	}
	id := strconv.Itoa(uid)
	account, err := lookup(id)
	if ctx.Err() != nil || err != nil || account == nil || account.Uid != id || !profile.ValidPath(account.HomeDir) ||
		files.Binding.Root != account.HomeDir+"/Library/Application Support/io.github.legrch.farol/farol-state/go-core" {
		return PackageLoan{}, fail(false, ctx.Err())
	}
	files.Home = account.HomeDir
	files.Location = "legacy"
	return NewPackageLoan(files), nil
}
