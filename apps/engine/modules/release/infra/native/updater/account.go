//go:build darwin || linux

package updater

import (
	"context"
	"os"
	"os/user"
	"runtime"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/pkg/trace"
)

// Account is the owner of this process in the account database.
type Account struct{}

var _ client.HelperAccount = Account{}

func (Account) Home(ctx context.Context) (string, error) {
	if trace.On {
		return trace.Home(), nil
	}
	return homeOf(ctx, os.Getuid(), os.Geteuid(), user.LookupId)
}

func homeOf(ctx context.Context, uid, effective int, lookup func(string) (*user.User, error)) (string, error) {
	if ctx == nil || uid <= 0 || uid != effective {
		return "", fail(false)
	}
	id := strconv.Itoa(uid)
	account, err := lookup(id)
	if ctx.Err() != nil || err != nil || account == nil || account.Uid != id || !profile.ValidPath(account.HomeDir) {
		return "", fail(false, ctx.Err())
	}
	return account.HomeDir, nil
}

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
	home, err := homeOf(ctx, uid, effective, lookup)
	if err != nil {
		return PackageLoan{}, err
	}
	if files.Binding.Root != home+"/Library/Application Support/io.github.legrch.farol/farol-state/go-core" {
		return PackageLoan{}, fail(false, ctx.Err())
	}
	files.Home = home
	files.Location = "legacy"
	return NewPackageLoan(files), nil
}
