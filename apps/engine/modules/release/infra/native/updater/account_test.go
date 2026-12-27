//go:build darwin || linux

package updater

import (
	"context"
	"os"
	"os/user"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"github.com/legrch/farol/pkg/profile"
)

// The files are inert placeholders. Physical identities and package contents
// are checked later, when the invocation owner spends the loan.
func TestLegacyPackageLoan(t *testing.T) {
	const home = "/Users/fixture"
	t.Setenv("HOME", "/Users/ambient")
	files := PackageFiles{
		Binding: profile.Binding{Root: home + "/Library/Application Support/io.github.legrch.farol/farol-state/go-core", ProfileID: "test", Device: 1, Inode: 2},
		Private: new(os.File), Recovery: new(os.File), Application: new(os.File), Metadata: new(os.File),
		Selection: "attested", RecoveryID: strings.Repeat("a", 32),
	}
	for _, name := range []string{
		"valid", "root", "different effective uid", "lookup error", "missing account", "different uid",
		"empty home", "relative home", "unclean home", "ambient home", "other profile", "invalid binding",
		"caller home", "caller location", "invalid recovery id", "empty selection", "large selection",
		"missing private", "missing recovery", "missing application", "missing metadata", "before lookup", "during lookup",
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := files
			uid, effective := 501, 501
			account := &user.User{Uid: "501", HomeDir: home}
			switch name {
			case "root":
				uid, effective = 0, 0
				account.Uid = "0"
			case "different effective uid":
				effective = 502
			case "missing account":
				account = nil
			case "different uid":
				account.Uid = "502"
			case "empty home":
				account.HomeDir = ""
			case "relative home":
				account.HomeDir = "Users/fixture"
			case "unclean home":
				account.HomeDir += "/."
			case "ambient home":
				f.Binding.Root = strings.Replace(f.Binding.Root, home, "/Users/ambient", 1)
			case "other profile":
				f.Binding.Root += "/other"
			case "invalid binding":
				f.Binding.Inode = 0
			case "caller home":
				f.Home = home
			case "caller location":
				f.Location = "legacy"
			case "invalid recovery id":
				f.RecoveryID = strings.Repeat("A", 32)
			case "empty selection":
				f.Selection = ""
			case "large selection":
				f.Selection = strings.Repeat("x", input.MaxPackageSelection+1)
			case "missing private":
				f.Private = nil
			case "missing recovery":
				f.Recovery = nil
			case "missing application":
				f.Application = nil
			case "missing metadata":
				f.Metadata = nil
			case "before lookup":
				cancel()
			}
			loan, err := legacyPackageLoan(ctx, f, uid, effective, func(id string) (*user.User, error) {
				if id != "501" || ctx.Err() != nil {
					t.Fatal("looked up an inadmissible account")
				}
				if name == "during lookup" {
					cancel()
				}
				if name == "lookup error" {
					return account, os.ErrNotExist
				}
				return account, nil
			})
			if name != "valid" {
				if err == nil || loan.state != nil {
					t.Fatal("granted an invalid loan")
				}
				return
			}
			want := files
			want.Home, want.Location = home, "legacy"
			if err != nil || loan.state == nil || loan.state.files != want || loan.state.spent.Load() {
				t.Fatalf("expected unspent loan for account home: %v", err)
			}
		})
	}
}

func TestAccountHomeIsNotTheEnvironment(t *testing.T) {
	t.Setenv("HOME", "/Users/ambient")
	owner, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		t.Skip("no account database")
	}
	got, err := (Account{}).Home(t.Context())
	if os.Getuid() > 0 && (err != nil || got != owner.HomeDir) || got == "/Users/ambient" {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := (Account{}).Home(ctx); err == nil || got != "" {
		t.Fatal(got, err)
	}
}
