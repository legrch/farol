//go:build darwin || linux

package startup_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	domain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	command "github.com/legrch/farol/apps/engine/modules/release/inbound/cli/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	native "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
	"golang.org/x/sys/unix"
)

const transportID = "0123456789abcdef0123456789abcdef"

var transportSource = release.Build{Version: "0.1.0-owner.beta.1", BuildID: strings.Repeat("1", 64), Digest: strings.Repeat("2", 64)}

func transportManifest() selection.Manifest {
	return selection.Manifest{
		Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: selection.OwnerBeta,
		Product: "Farol", BundleID: "io.github.legrch.farol", Version: "0.2.0-owner.beta.1", BuildVersion: "15",
		SourceCommit: strings.Repeat("c", 40), SourceTreeDigest: strings.Repeat("d", 64),
		BuildID: strings.Repeat("b", 64), ArtifactSha256: strings.Repeat("e", 64), ArchiveSha256: strings.Repeat("f", 64),
		ArchiveName: "Farol-0.2.0-owner.beta.1-darwin-arm64.zip", ArchiveSize: 123, Platform: "darwin", Arch: "arm64", Signing: "unsigned",
	}
}

// The actual helper exchange with a disposable child. Its application callback
// substitutes for installation. Neither an artifact nor the installed app runs.
func TestClosedHelperContract(t *testing.T) {
	if len(os.Args) == 4 && os.Args[2] == "--" && os.Args[3] == command.OwnedName && os.Getenv("FAROL_TEST_HELPER_ROOT") != "" {
		os.Exit(runContractHelper())
	}
	for _, mode := range []string{"ok", "stale-ack"} {
		t.Run(mode, func(t *testing.T) { exerciseContract(t, mode) })
	}
}

func contractClaim(t *testing.T, root, name string) *os.File {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(root, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return file
}

func contractRequest(lease release.HelperIdentity) release.HelperRequest {
	m := transportManifest()
	location := "legacy"
	return release.HelperRequest{
		Schema: "farol.installed-update/1", Action: "apply", Home: "/fixture/home", InstallLocation: &location,
		OperationID: transportID, Source: release.HelperBuild(transportSource),
		Target: release.HelperBuild{Version: m.Version, BuildID: m.BuildID, Digest: m.ArtifactSha256},
		Drain:  release.HelperDrain{Status: "reconciled", AcceptedSource: transportSource.BuildID, AcceptedTarget: m.BuildID},
		PID:    42, ProcessStart: "Mon Oct 12 12:00:00 2026", WaitSeconds: 120,
		Predecessor: &release.HelperPredecessor{
			Kind: "confirmed_closed", StartedAt: "2026-10-12T12:00:00Z", LastQuitSHA256: strings.Repeat("d", 64),
			StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"},
		},
		LeaseIdentity: &lease, StagedIdentity: release.HelperIdentity{Device: "1", Inode: "3"}, StagedBirth: "4",
	}
}

func exerciseContract(t *testing.T, mode string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	root := t.TempDir()
	apps := filepath.Join(root, "Applications")
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(apps, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "promotion.lease"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	access, drain := contractClaim(t, root, "access"), contractClaim(t, root, "drain")
	until, _ := ctx.Deadline()
	promotion, err := lock.AcquirePromotion(ctx, exchangeDir(t, root), until)
	if err != nil {
		t.Fatal(err)
	}
	defer promotion.Close()
	slot, err := lock.AcquireSlot(ctx, exchangeDir(t, apps), until)
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	var lease release.HelperIdentity
	if err = promotion.WithFile(ctx, func(_ *os.File, id lock.Identity) error { lease = release.HelperIdentity(id); return nil }); err != nil {
		t.Fatal(err)
	}
	r := contractRequest(lease)
	raw, err := input.EncodeClosed(r)
	if err != nil {
		t.Fatal(err)
	}
	binder := protocolapp.Binder{Parser: inputapp.NewRequests(input.JSONDecoder{}), Codec: protocol.JSONCodec{}}
	parent, err := binder.BindClosed(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}

	holder := native.NewChildExit()
	var child release.HelperSelfIdentity
	starts := 0
	sender := native.OwnedSender{Promotion: promotion, Slot: slot, Start: func(_ context.Context, target release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
		starts++
		if starts != 1 || target != release.Build(r.Target) || len(files) != 7 || files[4] != nil || files[5] != nil {
			return child, os.ErrInvalid
		}
		// The fake profile and drain claims have independent named inodes.
		files[4], files[5] = access, drain
		cmd := exec.Command(os.Args[0], "-test.run=^TestClosedHelperContract$", "--", command.OwnedName)
		cmd.Env = []string{"FAROL_TEST_HELPER_ROOT=" + root, "FAROL_TEST_HELPER_MODE=" + mode}
		cmd.ExtraFiles = files
		cmd.Stdout = holder.Output()
		cmd.WaitDelay = time.Second
		if e := cmd.Start(); e != nil {
			return child, e
		}
		child = release.HelperSelfIdentity{PID: int64(cmd.Process.Pid), ProcessStart: "fixture"}
		return child, holder.Retain(cmd, child)
	}}
	var ack, continuation []byte
	var rejected error
	before, confirm := 0, 0
	err = sender.Exchange(ctx, raw, lease, release.Build(r.Target), func(active context.Context) error { return active.Err() },
		func(active context.Context, h release.HelperSelfIdentity) error {
			before++
			if h != child {
				return os.ErrInvalid
			}
			return active.Err()
		}, func(active context.Context, h release.HelperSelfIdentity, b []byte) ([]byte, error) {
			confirm++
			if before != 1 || h != child {
				return nil, os.ErrInvalid
			}
			ack = bytes.Clone(b)
			continuation, rejected = parent.ConfirmClosed(active, b)
			return continuation, rejected
		})
	exit, waitErr := holder.WaitClosed(ctx, child)
	if waitErr != nil || exit.Code == nil || exit.Helper != child || exit.Signal != "" || starts != 1 || before != 1 || confirm != 1 {
		t.Fatalf("exchange=%v wait=%v child=%+v starts=%d before=%d confirm=%d", err, waitErr, exit, starts, before, confirm)
	}
	terminal, terminalErr := parent.Terminal(ctx, exit.Output)
	if mode == "stale-ack" {
		var refusal *protocolapp.Failure
		if err == nil || !errors.As(rejected, &refusal) || refusal.Code != "continue_identity" || len(continuation) != 0 || *exit.Code != 79 || terminalErr == nil || terminal.Kind != domain.Unknown {
			t.Fatalf("crossed ACK: %v, %v, %d bytes, exit=%d, terminal=%+v %v", err, rejected, len(continuation), *exit.Code, terminal, terminalErr)
		}
		return
	}
	if err != nil || *exit.Code != 0 || terminalErr != nil || terminal != domain.Executed(r.OperationID, "verified", "") {
		t.Fatalf("exchange=%v exit=%d terminal=%+v %v", err, *exit.Code, terminal, terminalErr)
	}
	observed, err := json.Marshal(map[string]string{
		"helper": command.OwnedName, "request": string(raw), "ack": string(ack), "continuation": string(continuation), "terminal": string(exit.Output),
	})
	if err != nil {
		t.Fatal(err)
	}
	verify := exec.CommandContext(ctx, "node", "testdata/protocol.mjs")
	verify.Stdin = bytes.NewReader(observed)
	verify.Env = []string{"HOME=" + root, "TMPDIR=" + root, "PATH=" + os.Getenv("PATH")}
	if out, e := verify.CombinedOutput(); e != nil {
		t.Fatalf("supervisor contract: %v: %s", e, out)
	}
}
