//go:build darwin || linux

package chat_test

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/role"
)

// mutableProfile is the first launch over a new profile with mutation storage.
func mutableProfile(t *testing.T, owner, desktop string) role.Launch {
	t.Helper()
	role.Native(t)
	root := filepath.Join(role.Directory(t), desktop, "farol-state", "go-core")
	for _, name := range []string{"computer/mutations", "chat", "task"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var stat unix.Stat_t
	if err := unix.Lstat(root, &stat); err != nil {
		t.Fatal(err)
	}
	return role.Launch{
		Profile: profile.Binding{
			ProfileID: freshID(t),
			Root:      root,
			Device:    uint64(stat.Dev),
			Inode:     stat.Ino,
		},
		OwnerID:           owner,
		ComputerID:        freshID(t),
		Home:              root,
		StoreMode:         "create",
		HostLifetimeID:    role.Host,
		ChildLaunchID:     role.Child,
		SettingsMutations: true,
		StateDirectory:    filepath.Dir(root),
	}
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

// workspaceBelow is a folder with one file, outside the profile.
func workspaceBelow(t *testing.T, base, content string) (folder, file string) {
	t.Helper()
	folder = filepath.Join(base, "workspace")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(folder, "note.md")
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return folder, file
}

func seamMutationRoot(t *testing.T, computer string) mutationrepo.Root {
	t.Helper()
	q, err := os.Lstat(computer)
	if err != nil {
		t.Fatal(err)
	}
	s := q.Sys().(*syscall.Stat_t)
	return mutationrepo.Root{
		Path:     computer,
		Device:   uint64(s.Dev),
		Inode:    s.Ino,
		OwnerUID: s.Uid,
	}
}
