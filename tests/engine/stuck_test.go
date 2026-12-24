//go:build darwin || linux

package engine

import (
	"bytes"
	"crypto/sha256"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tree is every file of the profile's state with a digest of its bytes.
func (fx *fixture) tree(t *testing.T) map[string][sha256.Size]byte {
	t.Helper()
	found := map[string][sha256.Size]byte{}
	must(t, filepath.WalkDir(fx.state, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		found[strings.TrimPrefix(path, fx.state)] = sha256.Sum256(raw)
		return err
	}))
	return found
}

// refusedBeside starts a second core over the profile of one that lives and
// waits for it to leave.
func (fx *fixture) refusedBeside(t *testing.T) string {
	t.Helper()
	command := fx.serve("second")
	var said bytes.Buffer
	command.Stderr = &said
	input, err := command.StdinPipe()
	must(t, err)
	defer input.Close()
	must(t, command.Start())
	left := make(chan error, 1)
	go func() { left <- command.Wait() }()
	select {
	case err := <-left:
		if err == nil {
			t.Fatal("a second core served the profile:", said.String())
		}
		return said.String()
	case <-time.After(answerBound):
		_ = command.Process.Kill()
		<-left
		t.Fatal("the second core did not leave:", said.String())
		return ""
	}
}

// A core started beside one that lives owns nothing of the profile and writes
// nothing: the living one still admits the member of its connector.
func TestASecondCoreChangesNothingOfTheLivingOne(t *testing.T) {
	t.Parallel()
	fx, e, _ := serving(t)
	before := fx.tree(t)
	fx.refusedBeside(t)
	if after := fx.tree(t); !maps.Equal(before, after) {
		t.Fatalf("the second core wrote: %d files before, %d after", len(before), len(after))
	}
	e.joins()
	e.end(t)
}
