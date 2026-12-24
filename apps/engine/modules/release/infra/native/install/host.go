// Package install is the native filesystem, process and account side of the
// Release install swap. It observes and holds; the Release install service
// decides. Every refusal is an installdomain.Error with today's code.
package install

import (
	"crypto/rand"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
)

// Host is this process, its platform and its account.
type Host struct{}

// Platform refuses every platform but darwin.
func (Host) Platform() error {
	if runtime.GOOS != "darwin" {
		return installdomain.New(installdomain.PlatformUnsupported)
	}
	return nil
}

// Account is the current account with its fixed installer custody and
// production profile directories.
func (Host) Account() (client.InstallAccount, error) {
	account, err := user.Current()
	if err != nil {
		return client.InstallAccount{}, err
	}
	return client.InstallAccount{
		Home:    account.HomeDir,
		Custody: filepath.Join(account.HomeDir, "Library", "Application Support", "io.github.legrch.farol-installer"),
		Profile: filepath.Join(account.HomeDir, "Library", "Application Support", "io.github.legrch.farol"),
	}, nil
}

// TargetBackend refuses unless this executable is the same file as the
// regular extracted target backend in evidence.
func (Host) TargetBackend(evidence string) error {
	self, err := os.Executable()
	expectedBackend := filepath.Join(evidence, "extracted", "Farol.app", "Contents", "Resources", "app", "farol-backend")
	selfInfo, selfErr := os.Stat(self)
	expectedInfo, expectedErr := os.Lstat(expectedBackend)
	if err != nil || selfErr != nil || expectedErr != nil || !expectedInfo.Mode().IsRegular() || !os.SameFile(selfInfo, expectedInfo) {
		return installdomain.New(installdomain.TargetBackendRequired)
	}
	return nil
}

// PID is this process.
func (Host) PID() int { return os.Getpid() }

// Nonce is 16 random bytes.
func (Host) Nonce() ([16]byte, error) {
	var bytes [16]byte
	_, err := rand.Read(bytes[:])
	return bytes, err
}
