package custody

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestACopyThatStaysIsSaid(t *testing.T) {
	file, root := open(t)
	if err := file.SaveCredential(connector.NewSecret(first)); err != nil {
		t.Fatal(err)
	}
	copied := left(t, root, died)
	file.synced = func(string) error { return errors.New("the folder was not synced") }
	if err := file.SweepCredentials(); err == nil {
		t.Fatal("a removal that may not last")
	}
	if os.Geteuid() == 0 {
		t.Skip("root removes a file from any folder")
	}
	left(t, root, died)
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0o700)
	err := file.SweepCredentials()
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	quiet(t, err, root)
	if _, err := os.Lstat(copied); err != nil {
		t.Fatal(err)
	}
}

type clientExit func(context.Context) error

func (f clientExit) Left(ctx context.Context) error {
	return f(ctx)
}
