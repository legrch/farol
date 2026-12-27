//go:build darwin || linux

package preservation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"golang.org/x/sys/unix"
)

// This fixture uses temporary files; it does not qualify an installed update.
func captureFixture(t *testing.T) (Request, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(root, "Applications", "Farol.app")
	profile := filepath.Join(root, "Library", "Application Support", "io.github.legrch.farol")
	state := filepath.Join(profile, "farol-state")
	mutation := filepath.Join(state, "secure-mcp-connector", "computer-authority", "execution-fence-mutation.lock")
	parent := filepath.Join(root, "saved")
	for _, d := range []struct {
		path string
		mode os.FileMode
	}{{filepath.Join(app, "Contents"), 0755}, {mutation, 0700}, {parent, 0700}} {
		if err := os.MkdirAll(d.path, d.mode); err != nil {
			t.Fatal(err)
		}
	}
	// MkdirAll uses the leaf mode for all newly created ancestors.
	for _, d := range []string{filepath.Join(root, "Applications"), app, filepath.Join(app, "Contents")} {
		if err := os.Chmod(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{profile, state, filepath.Join(state, "secure-mcp-connector"), filepath.Join(state, "secure-mcp-connector", "computer-authority"), mutation, parent} {
		if err := os.Chmod(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "run"), []byte("run"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "config.json"), []byte(`{"enabled":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	open := func(p string) *os.File {
		f, e := os.Open(p)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	var st unix.Stat_t
	if err := unix.Stat(state, &st); err != nil {
		t.Fatal(err)
	}
	proof := updater.Closure{Desktop: release.HelperSelfIdentity{PID: 42, ProcessStart: "start"}, Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "2026-12-27T03:00:00.000Z", LastQuitSHA256: strings.Repeat("c", 64), StateIdentity: release.HelperIdentity{Device: strconv.FormatUint(uint64(st.Dev), 10), Inode: strconv.FormatUint(st.Ino, 10)}}, MarkerAbsent: true, Drained: true, ProcessGone: true}
	return Request{Applications: open(filepath.Dir(app)), Application: open(app), Profile: open(profile), Parent: open(parent), Mutation: open(mutation), Source: release.Build{Digest: "76e6d78e06754c6b43fc8a68ebdb17b9a953713528122e0cd67cb150c4e5da13", Version: "1.2.3", BuildID: strings.Repeat("b", 64)}, Proof: proof, Observe: func(context.Context) (updater.Closure, error) { return proof, nil }}, profile
}

func TestCaptureRoundTrip(t *testing.T) {
	req, profile := captureFixture(t)
	pair, err := Capture(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if pair == nil {
		t.Fatal("nil pair")
	}
	if err := pair.Verify(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256([]byte(`{"enabled":true}`))
	if pair.SettingsSHA256() != hex.EncodeToString(want[:]) {
		t.Fatalf("settings digest %q", pair.SettingsSHA256())
	}
	if len(pair.ProfileDigest()) != 64 {
		t.Fatalf("profile digest %q", pair.ProfileDigest())
	}
	for _, tc := range []struct{ path, want string }{{filepath.Join(pair.Root(), "Farol.app", "Contents", "run"), "run"}, {filepath.Join(pair.Root(), "profile", "farol-state", "config.json"), `{"enabled":true}`}} {
		b, e := os.ReadFile(tc.path)
		if e != nil || string(b) != tc.want {
			t.Fatalf("%s: %q, %v", tc.path, b, e)
		}
	}
	if _, err := os.Lstat(filepath.Join(pair.Root(), "profile", "farol-state", "secure-mcp-connector", "computer-authority", "execution-fence-mutation.lock")); !os.IsNotExist(err) {
		t.Fatalf("transient lock copied: %v", err)
	}
	if err := os.WriteFile(filepath.Join(profile, "farol-state", "later-staging"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := pair.Verify(context.Background()); err != nil {
		t.Fatalf("later live staging: %v", err)
	}
	for _, f := range []*os.File{req.Application, req.Profile, req.Parent, req.Mutation} {
		if _, err := f.Stat(); err != nil {
			t.Fatalf("borrowed fd closed: %v", err)
		}
	}
}

func TestCaptureTamperRevokes(t *testing.T) {
	for _, kind := range []string{"profile", "receipt", "mode only"} {
		t.Run(kind, func(t *testing.T) {
			req, _ := captureFixture(t)
			pair, err := Capture(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(pair.Root(), "preservation.json")
			if kind == "profile" {
				path = filepath.Join(pair.Root(), "profile", "farol-state", "config.json")
			}
			original, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if kind != "profile" {
				info, e := os.Stat(path)
				if e != nil || info.Mode().Perm() != 0400 {
					t.Fatal("receipt mode", e)
				}
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "mode only" {
				if e = pair.Verify(t.Context()); e == nil {
					t.Fatal("accepted writable receipt")
				}
				return
			}
			if e = os.WriteFile(path, append(original, ' '), 0600); e != nil {
				t.Fatal(e)
			}
			if e = pair.Verify(context.Background()); e == nil {
				t.Fatal("tampering accepted")
			}
			if e = os.WriteFile(path, original, 0600); e != nil {
				t.Fatal(e)
			}
			if e = pair.Verify(context.Background()); e == nil {
				t.Fatal("tampering did not permanently revoke pair")
			}
		})
	}
}

func TestCaptureChangedClosure(t *testing.T) {
	req, _ := captureFixture(t)
	changed := req.Proof
	changed.Receipt.LastQuitSHA256 = strings.Repeat("d", 64)
	req.Observe = func(context.Context) (updater.Closure, error) { return changed, nil }
	pair, err := Capture(context.Background(), req)
	if err == nil || pair != nil {
		t.Fatal("changed closure produced usable pair")
	}
}

func TestCaptureScopesSharedParentToThePhysicalSlot(t *testing.T) {
	parent := unix.Stat_t{Dev: 1, Ino: 2, Mode: unix.S_IFDIR | 0775, Gid: 80}
	const app = "/Applications/Farol.app"
	if !permittedParent(app, "/Applications", true, parent, parent) {
		t.Fatal("shared installation refused")
	}
	if permittedParent(app, "/Applications", false, parent, parent) || permittedParent("/else/Applications/Farol.app", "/else/Applications", true, parent, parent) {
		t.Fatal("relaxed an ordinary parent")
	}
	parent.Gid = 20
	if permittedParent(app, "/Applications", true, parent, parent) {
		t.Fatal("unapproved group")
	}
	r, _ := captureFixture(t)
	r.Applications = r.Parent
	if got, err := Capture(t.Context(), r); err == nil || got != nil {
		t.Fatal("accepted unrelated slot descriptor")
	}
}
