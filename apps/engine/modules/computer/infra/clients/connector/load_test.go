//go:build darwin || linux

package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// published writes a launch file as the engine encodes it, beside where its
// socket would be.
func published(t *testing.T) (file, content string) {
	t.Helper()
	root := private(t, connectorParent, "farol-mcp-")
	data, err := Codec{}.EncodeLaunch(clientport.EncodeLaunchParams{
		Opened: opened(connector.Endpoint{
			SocketPath: filepath.Join(root, socketName),
			Token:      secret,
			Binding: identity.Binding{
				BuildID:             "build",
				ProfileID:           "profile",
				BackendGeneration:   "backend",
				RuntimeID:           "runtime",
				ConnectorGeneration: "1",
			},
		}),
		LifecycleRoot: "/var/lifecycle",
	})
	if err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(root, launchName)
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return file, string(data)
}

func refused(t *testing.T, name, file string) {
	t.Helper()
	launch, err := Entry{}.Load(file)
	if err == nil || launch.SHA256 != "" || launch.Opened.Endpoint.Token != "" {
		t.Error("accepted", name)
		return
	}
	kind(t, err, failure.Refused, secret)
	if err.Error() != "COMPUTER_MCP_GO_LAUNCH_UNAVAILABLE" || strings.Contains(err.Error(), file) {
		t.Error("error", name, err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestLoadAcceptsWhatTheEnginePublishes(t *testing.T) {
	file, _ := published(t)
	launch, err := Entry{}.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if launch.LifecycleRoot != "/var/lifecycle" || launch.Opened.Endpoint.Token != secret || launch.Opened.Execution.TurnID != "turn" || len(launch.SHA256) != 64 {
		t.Fatal("fields lost")
	}
}

func TestLoadRefusesTheFilesystem(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, file, content string) string{
		"missing": func(t *testing.T, file, _ string) string { must(t, os.Remove(file)); return file },
		"relative": func(*testing.T, string, string) string {
			return launchName
		},
		"not clean": func(_ *testing.T, file, _ string) string { return filepath.Dir(file) + "//" + launchName },
		"another name": func(t *testing.T, file, _ string) string {
			other := file + ".other"
			must(t, os.Rename(file, other))
			return other
		},
		"symlink": func(t *testing.T, file, _ string) string {
			must(t, os.Rename(file, file+".real"))
			must(t, os.Symlink(file+".real", file))
			return file
		},
		"linked root": func(t *testing.T, file, _ string) string {
			link := filepath.Join(private(t, connectorParent, "farol-link-"), "link")
			must(t, os.Symlink(filepath.Dir(file), link))
			return filepath.Join(link, launchName)
		},
		"hard link": func(t *testing.T, file, _ string) string { must(t, os.Link(file, file+".2")); return file },
		"readable by others": func(t *testing.T, file, _ string) string {
			must(t, os.Chmod(file, 0o640))
			return file
		},
		"read only":  func(t *testing.T, file, _ string) string { must(t, os.Chmod(file, 0o400)); return file },
		"sticky bit": func(t *testing.T, file, _ string) string { must(t, unix.Chmod(file, 0o1600)); return file },
		"open root": func(t *testing.T, file, _ string) string {
			must(t, os.Chmod(filepath.Dir(file), 0o750))
			return file
		},
		"directory": func(t *testing.T, file, _ string) string {
			must(t, os.Remove(file))
			must(t, os.Mkdir(file, 0o600))
			return file
		},
		"pipe": func(t *testing.T, file, _ string) string {
			must(t, os.Remove(file))
			must(t, unix.Mkfifo(file, 0o600))
			return file
		},
		"empty": func(t *testing.T, file, _ string) string { must(t, os.WriteFile(file, nil, 0o600)); return file },
		"too large": func(t *testing.T, file, content string) string {
			must(t, os.WriteFile(file, []byte(content+strings.Repeat(" ", launchBytes)), 0o600))
			return file
		},
	} {
		file, content := published(t)
		refused(t, name, change(t, file, content))
	}
}

func opening(t *testing.T, file string) *heldLaunch {
	t.Helper()
	held, ok := openLaunch(file, uint32(os.Getuid()))
	if !ok {
		t.Fatal("the fixture itself is refused")
	}
	t.Cleanup(held.close)
	return held
}

// aside renames the root away and makes another private directory in its place.
func aside(t *testing.T, root string) (moved string) {
	t.Helper()
	moved = root + "-aside"
	must(t, os.Rename(root, moved))
	t.Cleanup(func() { must(t, os.RemoveAll(moved)) })
	must(t, os.Mkdir(root, 0o700))
	must(t, os.Chmod(root, 0o700))
	return moved
}

// The same bytes under the same name are not the file that was opened.
func TestReadRefusesAFileReplacedAfterOpening(t *testing.T) {
	for name, substitute := range map[string]func(t *testing.T, file, content string){
		"the file": func(t *testing.T, file, content string) {
			other := file + ".other"
			must(t, os.WriteFile(other, []byte(content), 0o600))
			must(t, os.Rename(other, file))
		},
		// The opened file itself is untouched: only its name can tell.
		"the folder above it": func(t *testing.T, file, content string) {
			aside(t, filepath.Dir(file))
			must(t, os.WriteFile(file, []byte(content), 0o600))
		},
	} {
		file, content := published(t)
		held := opening(t, file)
		substitute(t, file, content)
		if data, ok := held.read(); ok || data != nil {
			t.Error("accepted", name)
		}
	}
}

// The file is the one that was read, in another directory under the root's name.
func TestAdmitRefusesAReplacedRoot(t *testing.T) {
	file, _ := published(t)
	held := opening(t, file)
	data, ok := held.read()
	if !ok {
		t.Fatal("not read")
	}
	var before, after unix.Stat_t
	must(t, unix.Lstat(file, &before))
	moved := aside(t, filepath.Dir(file))
	must(t, os.Rename(filepath.Join(moved, launchName), file))
	must(t, unix.Lstat(file, &after))
	if before.Ino != after.Ino {
		t.Fatal("fixture: another file")
	}
	launch, ok := held.admit(data)
	if ok || launch.SHA256 != "" || launch.LifecycleRoot != "" || launch.Opened.Endpoint.Token != "" {
		t.Error("accepted")
	}
}

// The largest admitted file is accepted, so the bound above is the refusal.
func TestLoadAcceptsTheLargestFile(t *testing.T) {
	file, content := published(t)
	must(t, os.WriteFile(file, []byte(content+strings.Repeat(" ", launchBytes-len(content))), 0o600))
	launch, err := Entry{}.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	// The digest is of the bytes on disk, whitespace included.
	data, err := os.ReadFile(file)
	must(t, err)
	if want := sha256.Sum256(data); launch.SHA256 != hex.EncodeToString(want[:]) {
		t.Error("digest", launch.SHA256)
	}
}

// Only root can give a file away, so another owner is asked about as another
// user.
func TestLoadRefusesAnotherOwner(t *testing.T) {
	file, _ := published(t)
	user := uint32(os.Getuid())
	if _, ok := load(file, user+1); ok {
		t.Fatal("accepted another user's root")
	}
	var stat unix.Stat_t
	must(t, unix.Lstat(file, &stat))
	if !privateFile(&stat, user) || privateFile(&stat, user+1) {
		t.Fatal("file owner is not checked")
	}
	if _, ok := privateRoot(filepath.Dir(file), user+1); ok {
		t.Fatal("root owner is not checked")
	}
}

func TestAChangedFileIsTold(t *testing.T) {
	a := unix.Stat_t{
		Ino:  1,
		Size: 2,
	}
	for name, change := range map[string]func(*unix.Stat_t){
		"device": func(s *unix.Stat_t) { s.Dev++ },
		"inode":  func(s *unix.Stat_t) { s.Ino++ },
		"size":   func(s *unix.Stat_t) { s.Size++ },
		"mtime":  func(s *unix.Stat_t) { s.Mtim.Nsec++ },
		"ctime":  func(s *unix.Stat_t) { s.Ctim.Nsec++ },
	} {
		b := a
		change(&b)
		if unchanged(&a, &b) {
			t.Error(name)
		}
	}
	if !unchanged(&a, &a) {
		t.Error("same")
	}
}

func TestLoadRefusesTheContent(t *testing.T) {
	sound, content := published(t)
	root := filepath.Dir(sound)
	socket := filepath.Join(root, socketName)
	replace := func(old, new string) func(string) string {
		return func(content string) string {
			changed := strings.Replace(content, old, new, 1)
			if changed == content {
				t.Fatal("fixture: not found", old)
			}
			return changed
		}
	}
	for name, change := range map[string]func(string) string{
		"malformed":       func(c string) string { return c[:len(c)/2] },
		"not an object":   func(string) string { return `[]` },
		"null":            func(string) string { return `null` },
		"trailing":        func(c string) string { return c + `{}` },
		"invalid utf-8":   replace("/var/lifecycle", "/var/\xff"),
		"unknown field":   replace(`{"schema"`, `{"extra":1,"schema"`),
		"unknown inside":  replace(`"endpoint":{`, `"endpoint":{"extra":1,`),
		"duplicate key":   replace(`{"schema"`, `{"schema":"farol-go-connector/1","schema"`),
		"missing field":   replace(`,"lifecycleRoot":"/var/lifecycle"`, ""),
		"renamed field":   replace(`"lifecycleRoot"`, `"LifecycleRoot"`),
		"schema":          replace("farol-go-connector/1", "farol-go-connector/2"),
		"lifecycle":       replace("/var/lifecycle", "var/lifecycle"),
		"unclean":         replace("/var/lifecycle", "/var/../lifecycle"),
		"token":           replace(secret, "short"),
		"socket name":     replace(socket, filepath.Join(root, "other.sock")),
		"socket parent":   replace(socket, filepath.Join("/var/tmp", filepath.Base(root), socketName)),
		"socket deeper":   replace(socket, filepath.Join(root, "farol-mcp-1", socketName)),
		"socket root":     replace(socket, filepath.Join(connectorParent, "other-root", socketName)),
		"socket root end": replace(socket, filepath.Join(connectorParent, "farol-mcp-", socketName)),
		"another root":    replace(socket, filepath.Join(connectorParent, "farol-mcp-elsewhere", socketName)),
		"socket unclean":  replace(socket, root+"/./"+socketName),
	} {
		must(t, os.WriteFile(sound, []byte(change(content)), 0o600))
		refused(t, name, sound)
	}
	must(t, os.WriteFile(sound, []byte(content), 0o600))
	if _, err := (Entry{}).Load(sound); err != nil {
		t.Fatal("the fixture itself", err)
	}
}

// A root that the engine would not have named is refused even with its socket
// beside the file.
func TestLoadRefusesAForeignRootName(t *testing.T) {
	file, content := published(t)
	root := filepath.Dir(file)
	other := private(t, connectorParent, "other-")
	moved := filepath.Join(other, launchName)
	must(t, os.WriteFile(moved, []byte(strings.ReplaceAll(content, root, other)), 0o600))
	refused(t, "root name", moved)
}
