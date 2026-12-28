//go:build darwin || linux

package recovery_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatinspection "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	inspectioncommand "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/inspection"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/role"
	"golang.org/x/sys/unix"
)

// The core checks a folder for an edit only under a build named by a digest, as
// every packaged build is.
func init() { boot.BuildID = strings.Repeat("e0", 32) }

// mutableProfile is the first launch over a new profile with mutation storage
// and identities of its own. A desktop's name puts the profile where that
// desktop keeps it, which the recovery commands require.
func mutableProfile(t *testing.T, owner, desktop string) role.Launch {
	t.Helper()
	role.Native(t)
	return profileBelow(t, role.Directory(t), owner, desktop)
}

func profileBelow(t *testing.T, base, owner, desktop string) role.Launch {
	t.Helper()
	root := filepath.Join(base, "profile")
	if desktop != "" {
		root = filepath.Join(base, desktop, "farol-state", "go-core")
	}
	for _, name := range []string{"computer/mutations", "chat", "task"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var stat unix.Stat_t
	if err := unix.Lstat(root, &stat); err != nil {
		t.Fatal(err)
	}
	return role.Launch{Profile: profile.Binding{ProfileID: freshID(t), Root: root, Device: uint64(stat.Dev), Inode: stat.Ino},
		OwnerID: owner, ComputerID: freshID(t), Home: root, StoreMode: "create", HostLifetimeID: role.Host, ChildLaunchID: role.Child, SettingsMutations: true}
}

// freshID is a new version 4 UUID.
func freshID(t *testing.T) string {
	t.Helper()
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		t.Fatal(err)
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[:4], value[4:6], value[6:8], value[8:10], value[10:])
}

func handoffRoots(launch role.Launch, chat profile.Root) handoffrepo.Roots {
	return handoffrepo.RootsOf(launch.Profile, chat, chathandoff.RecordValidator{})
}

// chatInspection is the inspection role as boot registers it.
func chatInspection() inspectioncommand.Dependencies { return container.ChatInspection(boot.BuildID) }

// inspectTerminatedProfile runs the composed terminated-profile inspection.
func inspectTerminatedProfile(ctx context.Context, in terminatedProfileInspectionInput, visit func(terminatedProfileInspection) error) error {
	_, err := chatInspection().Terminated(ctx, chatinspection.TerminatedQuery{Input: in, Visit: visit})
	return err
}

// recoverySnapshot is the bytes and the identity of every file of the stores of
// a profile, by path.
func recoverySnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range []string{"chat", "task", filepath.Join("computer", "mutations"), "workspace"} {
		if name == "workspace" {
			if _, err := os.Lstat(filepath.Join(root, name)); os.IsNotExist(err) {
				out[name] = "absent"
				continue
			} else if err != nil {
				t.Fatal(err)
			}
		}
		err := filepath.WalkDir(filepath.Join(root, name), func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() && name != "workspace" {
				return nil
			}
			var data []byte
			if entry.Type().IsRegular() {
				data, err = os.ReadFile(path)
				if err != nil {
					return err
				}
			} else if !entry.IsDir() {
				return fmt.Errorf("unexpected non-regular recovery fixture: %s", path)
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			// Reads may update access time; content, identity and change times must stay intact.
			var physical unix.Stat_t
			if err := unix.Lstat(path, &physical); err != nil {
				return err
			}
			out[strings.TrimPrefix(path, root)] = fmt.Sprintf("%o:%d:%d:%d:%d:%d:%d:%v:%v:%s", info.Mode(), physical.Dev, physical.Ino, physical.Uid, physical.Gid, physical.Nlink, physical.Size, physical.Mtim, physical.Ctim, data)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}
