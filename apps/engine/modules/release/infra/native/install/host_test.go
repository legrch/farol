package install

import (
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"testing"
)

var (
	_ client.InstallHost      = Host{}
	_ client.InstallFiles     = Files{}
	_ client.InstallProfile   = Profile{}
	_ client.InstallProcesses = Processes{}
)

func code(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestHostPlatform(t *testing.T) {
	want := ""
	if runtime.GOOS != "darwin" {
		want = "INSTALL_PLATFORM_UNSUPPORTED"
	}
	if got := code(Host{}.Platform()); got != want {
		t.Fatalf("platform = %q, want %q", got, want)
	}
}

func TestHostAccountPaths(t *testing.T) {
	account, err := Host{}.Account()
	current, currentErr := user.Current()
	if err != nil || currentErr != nil {
		t.Fatalf("account: %v, %v", err, currentErr)
	}
	support := filepath.Join(current.HomeDir, "Library", "Application Support")
	if account.Home != current.HomeDir || account.Custody != filepath.Join(support, "io.github.legrch.farol-installer") || account.Profile != filepath.Join(support, "io.github.legrch.farol") {
		t.Fatalf("account = %+v", account)
	}
}

func TestHostProcessAndNonce(t *testing.T) {
	if (Host{}).PID() != os.Getpid() {
		t.Fatal("PID is not this process")
	}
	a, errA := Host{}.Nonce()
	b, errB := Host{}.Nonce()
	if errA != nil || errB != nil || a == b || a == [16]byte{} {
		t.Fatalf("nonces %x %x: %v %v", a, b, errA, errB)
	}
}

// Only the running executable itself, as a regular file at the extracted
// backend path, is the target backend.
func TestHostTargetBackend(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ backend, want string }{
		{"", "INSTALL_TARGET_BACKEND_REQUIRED"},
		{"copy", "INSTALL_TARGET_BACKEND_REQUIRED"},
		{"symlink", "INSTALL_TARGET_BACKEND_REQUIRED"},
		{"link", ""},
	} {
		t.Run(tc.backend, func(t *testing.T) {
			evidence := t.TempDir()
			dir := filepath.Join(evidence, "extracted", "Farol.app", "Contents", "Resources", "app")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			backend := filepath.Join(dir, "farol-backend")
			var err error
			switch tc.backend {
			case "copy":
				err = os.WriteFile(backend, []byte("not the running executable"), 0700)
			case "symlink":
				err = os.Symlink(self, backend)
			case "link":
				if err = os.Link(self, backend); err != nil {
					t.Skipf("the running executable cannot be linked: %v", err)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := code(Host{}.TargetBackend(evidence)); got != tc.want {
				t.Fatalf("target backend = %q, want %q", got, tc.want)
			}
		})
	}
}
