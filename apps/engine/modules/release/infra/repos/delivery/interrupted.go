//go:build darwin || linux

package delivery

import (
	"context"
	"encoding/json"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
)

const retiringInterrupted = ".retiring-interrupted"

var interruptedDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// RetireInterrupted removes only the pending intent acknowledged by the exact
// interrupted-download receipt. A retirement that is cut off stays fenced until a
// start puts the intent back.
func (r *Repo) RetireInterrupted(ctx context.Context, parent *os.File, pending, receipt string) error {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return errChanged
	}
	return r.retireInterrupted(ctx, filepath.Join(account.HomeDir, "Library/Application Support/io.github.legrch.farol/installed-updates"), parent, pending, receipt)
}

func (r *Repo) retireInterrupted(ctx context.Context, root string, parent *os.File, pending, receipt string) error {
	pid := os.Getppid()
	if parent == nil || pid <= 1 || ctx.Err() != nil || !interruptedDigest.MatchString(pending) || !interruptedDigest.MatchString(receipt) {
		return errChanged
	}
	owner, err := r.Claim(root)
	if err != nil {
		return err
	}
	defer owner.Release()
	at := int(parent.Fd())
	current := func() bool {
		pinned, e := parent.Stat()
		named, n := os.Lstat(root)
		return e == nil && n == nil && named.IsDir() && os.SameFile(pinned, named) && ctx.Err() == nil && os.Getppid() == pid && owner.Current(nil)
	}
	read := func(name, digest string) ([]byte, bool) {
		b, _, e := Read(at, name)
		return b, e == nil && b != nil && digestOf(b) == digest
	}
	raw, ok := read(intentFile, pending)
	if !ok || !current() {
		return errChanged
	}
	intent, err := codec.DecodeDownload(raw)
	if err != nil || intent.Download == nil || (intent.Download.Phase != "downloading" && intent.Download.Phase != "verifying") {
		return errChanged
	}
	verifyReceipt := func() bool {
		rawReceipt, ok := read(interruptedFile, receipt)
		if !ok || codec.Damaged(rawReceipt) {
			return false
		}
		var envelope struct {
			Schema   string          `json:"schema"`
			Intent   json.RawMessage `json:"intent"`
			Outcome  string          `json:"outcome"`
			Observed string          `json:"observedAt"`
		}
		decoder := json.NewDecoder(strings.NewReader(string(rawReceipt)))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&envelope) != nil || envelope.Schema != "farol.interrupted-download/1" || envelope.Outcome != "producer-ended-stage-removed" {
			return false
		}
		if _, e := time.Parse(time.RFC3339Nano, envelope.Observed); e != nil {
			return false
		}
		saved, e := codec.DecodeDownload(envelope.Intent)
		return e == nil && reflect.DeepEqual(saved, intent)
	}
	absent := func() bool {
		name := domain.FolderPrefix + intent.Download.ID
		return r.absentIn(at, name) && r.absentIn(at, name+domain.RemovingSuffix) && r.absentIn(at, readyFile)
	}
	before := func() bool {
		_, ok := read(intentFile, pending)
		return ok && current() && verifyReceipt() && absent() && r.absentIn(at, retiringInterrupted)
	}
	if !before() {
		return errChanged
	}
	if err := r.system.exclusive(at, intentFile, retiringInterrupted); err != nil {
		return errChanged
	}
	after := func() bool {
		_, ok := read(retiringInterrupted, pending)
		return ok && r.absentIn(at, intentFile) && current() && verifyReceipt() && absent()
	}
	if !after() || r.system.sync(parent) != nil || !after() {
		return errChanged
	}
	if r.retireWitness(parent, retiringInterrupted, pending, func() bool { return current() && verifyReceipt() && absent() && r.absentIn(at, intentFile) }) != nil || r.system.sync(parent) != nil || !current() || !verifyReceipt() || !absent() || !r.absentIn(at, intentFile) || !r.absentIn(at, retiringInterrupted) {
		return errChanged
	}
	return nil
}
