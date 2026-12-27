//go:build darwin || linux

package updater

import (
	"context"
	"os"
	"os/user"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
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
