//go:build darwin || linux

package input_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	native "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
)

func TestReadInstallationTakesOnePrivateFile(t *testing.T) {
	digest := func(data string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(data))) }
	full := strings.Repeat("x", updater.InstallationLimit)
	for _, tc := range []struct {
		name, data string
		change     func(path string) error
		digest     string
		code       delivery.Code
	}{
		{name: "private", data: "{}"},
		{name: "largest", data: full},
		{name: "one byte more", data: full + "x", code: delivery.InputUnsafe},
		{name: "empty", code: delivery.InputUnsafe},
		{name: "another digest", data: "{}", digest: digest("[]"), code: delivery.InputChanged},
		{name: "replaced content", data: "{}", change: func(path string) error { return os.WriteFile(path, []byte("[]"), 0600) }, code: delivery.InputChanged},
		{name: "readable by the group", data: "{}", change: func(path string) error { return os.Chmod(path, 0640) }, code: delivery.InputUnsafe},
		{name: "second name", data: "{}", change: func(path string) error { return os.Link(path, path+".other") }, code: delivery.InputUnsafe},
		{name: "symbolic link", data: "{}", change: func(path string) error {
			return errors.Join(os.Rename(path, path+".real"), os.Symlink(path+".real", path))
		}, code: delivery.InputUnsafe},
		{name: "directory", data: "{}", change: func(path string) error { return errors.Join(os.Remove(path), os.Mkdir(path, 0700)) }, code: delivery.InputUnsafe},
		{name: "pipe", data: "{}", change: func(path string) error { return errors.Join(os.Remove(path), unix.Mkfifo(path, 0600)) }, code: delivery.InputUnsafe},
		{name: "gone", data: "{}", change: os.Remove, code: delivery.InputUnsafe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "request.json")
			if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.change != nil {
				if err := tc.change(path); err != nil {
					t.Fatal(err)
				}
			}
			expected := tc.digest
			if expected == "" {
				expected = digest(tc.data)
			}
			got, err := native.ReadInstallation(path, expected)
			if tc.code == "" {
				if err != nil || string(got) != tc.data {
					t.Fatal(len(got), err)
				}
				return
			}
			var failure *delivery.Failure
			if got != nil || !errors.As(err, &failure) || failure.Code != tc.code || failure.Unknown {
				t.Fatalf("got %d bytes, %v; want %s", len(got), err, tc.code)
			}
		})
	}
	for _, path := range []string{"", "request.json", "/a/../b"} {
		var failure *delivery.Failure
		if _, err := native.ReadInstallation(path, ""); !errors.As(err, &failure) || failure.Code != delivery.ArgumentsInvalid {
			t.Fatal(path, err)
		}
	}
}
