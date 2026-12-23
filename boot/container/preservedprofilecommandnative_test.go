//go:build darwin || linux

package container

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/recovery"
	domain "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// Actual in-process command return over disposable Unix pipes and native Go
// repositories/File/Chat. Browser, Settings/consent and initiating host are
// controlled fixtures. No Electron, process closure, attestation or host terminal
// recorder is proved. The shared fixture retains every success/failure directory.
type preservedCommandTerminal struct {
	code        int
	diagnostics string
	elapsed     time.Duration
	closeErr    error
	// Open descriptors of this process just before the command started and
	// just after it returned, before the test closed its original pipes.
	fdsBefore, fdsAfter map[int]preservedDescriptor
	fdsErr              error
}

// preservedDescriptor is the stable identity of one open descriptor.
type preservedDescriptor struct {
	dev, ino uint64
	mode     uint32
}

// preservedDescriptorNumber is f's descriptor number, read without switching
// f to blocking mode, so its deadlines keep working.
func preservedDescriptorNumber(f *os.File) (int, error) {
	conn, err := f.SyscallConn()
	if err != nil {
		return -1, err
	}
	n := -1
	if err := conn.Control(func(fd uintptr) { n = int(fd) }); err != nil {
		return -1, err
	}
	return n, nil
}

// preservedDescriptors snapshots this process's open descriptors by number
// with their fstat identity, leaving out the descriptors the listing itself
// holds: its own and the duplicate Darwin's directory reader takes, both of
// /dev/fd. A file of an earlier test may be closed between the listing and its
// fstat, by the collector for one. That listing describes no moment, so it is
// made again.
func preservedDescriptors() (map[int]preservedDescriptor, error) {
	snapshot, err := listDescriptors()
	for again := 0; again < 10 && errors.Is(err, unix.EBADF); again++ {
		snapshot, err = listDescriptors()
	}
	return snapshot, err
}

func listDescriptors() (map[int]preservedDescriptor, error) {
	dir, err := os.Open("/dev/fd")
	if err != nil {
		return nil, err
	}
	own, err := preservedDescriptorNumber(dir)
	if err != nil {
		return nil, errors.Join(err, dir.Close())
	}
	var listing unix.Stat_t
	if err := unix.Fstat(own, &listing); err != nil {
		return nil, errors.Join(err, dir.Close())
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, errors.Join(err, dir.Close())
	}
	snapshot := make(map[int]preservedDescriptor, len(names))
	for _, name := range names {
		fd, err := strconv.Atoi(name)
		if err != nil {
			return nil, errors.Join(err, dir.Close())
		}
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return nil, errors.Join(fmt.Errorf("descriptor %d: %w", fd, err), dir.Close())
		}
		if fd == own || st.Dev == listing.Dev && st.Ino == listing.Ino {
			continue
		}
		snapshot[fd] = preservedDescriptor{dev: uint64(st.Dev), ino: st.Ino, mode: uint32(st.Mode)}
	}
	return snapshot, dir.Close()
}

// requireSameDescriptors requires after to be before without the released
// descriptors, each by number and identity: the command leaked no
// descriptor, closed none it did not open, and left no number reused by
// another file. It cannot tell how often the command closed its own
// descriptors; a failed second close is the production close check's.
func requireSameDescriptors(t *testing.T, before, after map[int]preservedDescriptor, released []int) {
	t.Helper()
	want := make(map[int]preservedDescriptor, len(before))
	for fd, d := range before {
		want[fd] = d
	}
	for _, fd := range released {
		if _, ok := want[fd]; !ok {
			t.Fatalf("released host end %d was not open before the command", fd)
		}
		delete(want, fd)
	}
	if reflect.DeepEqual(want, after) {
		return
	}
	for fd, d := range want {
		if got, ok := after[fd]; !ok {
			t.Errorf("descriptor %d %+v was closed by the command", fd, d)
		} else if got != d {
			t.Errorf("descriptor %d changed from %+v to %+v", fd, d, got)
		}
	}
	for fd, d := range after {
		if _, ok := want[fd]; !ok {
			t.Errorf("descriptor %d %+v leaked from the command", fd, d)
		}
	}
	t.FailNow()
}

type preservedCommandPipe struct {
	input, output, hostInput, hostOutput *os.File
	reader                               *bufio.Reader
	terminal                             chan preservedCommandTerminal
	joined                               bool
	// released numbers the host ends the test closed while the command ran.
	released []int
}

// release closes one host end while the command runs, recording its number.
func (p *preservedCommandPipe) release(t *testing.T, f *os.File) {
	t.Helper()
	fd, err := preservedDescriptorNumber(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	p.released = append(p.released, fd)
}

func preservedCommandNativeArgs(profile profile.Binding) []string {
	return []string{"--profile", profile.ProfileID, "--profile-root", profile.Root, "--profile-device", strconv.FormatUint(profile.Device, 10), "--profile-inode", strconv.FormatUint(profile.Inode, 10), "--expected-build", BuildID}
}

func newPreservedCommandPipe(t *testing.T) *preservedCommandPipe {
	t.Helper()
	if !*preservedProfileNative {
		t.Skip("requires -preserved-profile-native")
	}
	input, hostInput, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { input.Close(); hostInput.Close() })
	hostOutput, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hostOutput.Close(); output.Close() })
	p := &preservedCommandPipe{input: input, output: output, hostInput: hostInput, hostOutput: hostOutput, reader: bufio.NewReader(hostOutput), terminal: make(chan preservedCommandTerminal, 1)}
	// Host-side test bounds do not replace the command's original deadline.
	if err := hostInput.SetWriteDeadline(time.Now().Add(8 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := hostOutput.SetReadDeadline(time.Now().Add(8 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *preservedCommandPipe) start(t *testing.T, args []string, deadline time.Time, dispatch bool, output io.Writer) {
	t.Helper()
	t.Cleanup(func() {
		if !p.joined {
			p.hostInput.Close()
			p.hostOutput.Close()
			p.input.Close()
			p.output.Close()
			select {
			case <-p.terminal:
				p.joined = true
			case <-time.After(3 * time.Second):
				t.Error("original command goroutine terminal UNKNOWN")
			}
		}
	})
	go func() {
		var diagnostics bytes.Buffer
		fdsBefore, beforeErr := preservedDescriptors()
		started := time.Now()
		var code int
		if dispatch {
			code = Run(append([]string{"prepare-preserved-recovery"}, args...), p.input, p.output, &diagnostics)
		} else {
			code = runPreservedProfilePreparationDeadline(args, p.input, output, &diagnostics, deadline)
		}
		elapsed := time.Since(started)
		fdsAfter, afterErr := preservedDescriptors()
		// Test owns the original descriptors; command owns only its duplicates.
		closeErr := errors.Join(p.input.Close(), p.output.Close())
		p.terminal <- preservedCommandTerminal{code, diagnostics.String(), elapsed, closeErr, fdsBefore, fdsAfter, errors.Join(beforeErr, afterErr)}
	}()
}

func (p *preservedCommandPipe) send(t *testing.T, raw []byte) {
	t.Helper()
	if n, err := p.hostInput.Write(raw); err != nil || n != len(raw) {
		t.Fatal("initiating-host pipe write incomplete", n, len(raw), err)
	}
}

func (p *preservedCommandPipe) finish(t *testing.T, code int) preservedCommandTerminal {
	t.Helper()
	select {
	case terminal := <-p.terminal:
		p.joined = true
		t.Logf("original command terminal: code=%d elapsed=%s original-pipes-closed=%t goroutine=joined descriptors=%d->%d", terminal.code, terminal.elapsed, terminal.closeErr == nil, len(terminal.fdsBefore), len(terminal.fdsAfter))
		if terminal.code != code || terminal.closeErr != nil {
			t.Fatal("unexpected original command return", terminal.code, terminal.closeErr, terminal.diagnostics)
		}
		// Every descriptor the command opened (its stream duplicates, the
		// profile and intent parents, the intent file, every claim and store)
		// is closed by its return, and it closed no descriptor it did not
		// own: the table is the same by number and identity, less the host
		// ends the test released, and the test's original pipes still close
		// (closeErr above).
		if terminal.fdsErr != nil {
			t.Fatal("descriptor snapshot unavailable", terminal.fdsErr)
		}
		requireSameDescriptors(t, terminal.fdsBefore, terminal.fdsAfter, p.released)
		wantDiagnostic := ""
		if code == 1 {
			wantDiagnostic = "PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"
		}
		if terminal.diagnostics != wantDiagnostic {
			t.Fatal("unsafe or missing diagnostic", terminal.diagnostics)
		}
		return terminal
	case <-time.After(8 * time.Second):
		t.Fatal("original command terminal UNKNOWN; no replacement launched")
		return preservedCommandTerminal{}
	}
}

func TestPreservedProfileCommandNativeExchangeRetainsExactSelectionAndArchive(t *testing.T) {
	for _, fault := range append([]string{"exact", "omitted-profile-limit", "ack-limit", "lost", "changed-digest", "changed-binding", "case", "nested-case", "duplicate", "unknown", "extra-value", "oversize", "late", "final-short", "final-late", "omitted-handoff-digest", "missing-handoff-id", "publication-short", "publication-vanished", "final-vanished", "final-full"}, append(malformedReceipts, malformedOwners...)...) {
		t.Run(fault, func(t *testing.T) {
			in, workspace := preservedProfileFixture(t, true)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var oldChat profile.Root
			var archiveBefore map[string]emptyRecoveryFile
			if err := inspectPreservedProfile(ctx, in, func(v preservedProfileInspection) error {
				oldChat = profile.Root(v.Chat)
				var err error
				archiveBefore, err = emptyRecoveryArchiveFiles(ctx, profile.Root(v.Chat))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			computerBefore := recoverySnapshot(t, in.Profile.Root)
			fileBefore, err := os.ReadFile(filepath.Join(workspace, "note.md"))
			if err != nil {
				t.Fatal(err)
			}
			hosted := in.Profile
			request := in
			request.Profile = recovery.RecoveryProfile{}
			raw, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			if fault == "omitted-handoff-digest" {
				// B-C2-HANDOFF, pinned as it is: this fixture's handoff chain has
				// no stage, so its selected digest is zero, and a selection that
				// omits the field is the same selection.
				if in.Selection.HandoffDigest != ([32]byte{}) {
					t.Fatal("fixture handoff digest is no longer zero")
				}
				var fields, selection map[string]json.RawMessage
				if err := json.Unmarshal(raw, &fields); err != nil || json.Unmarshal(fields["Selection"], &selection) != nil {
					t.Fatal("request JSON", err)
				}
				delete(selection, "HandoffDigest")
				if fields["Selection"], err = json.Marshal(selection); err != nil {
					t.Fatal(err)
				}
				if raw, err = json.Marshal(fields); err != nil {
					t.Fatal(err)
				}
			}
			if fault == "omitted-profile-limit" {
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(raw, &fields); err != nil {
					t.Fatal(err)
				}
				delete(fields, "Profile")
				raw, err = json.Marshal(fields)
				if err != nil {
					t.Fatal(err)
				}
				raw = append(raw, bytes.Repeat([]byte(" "), 65536-len(raw))...)
			}
			p := newPreservedCommandPipe(t)
			deadline := time.Now().Add(3 * time.Second)
			if fault == "late" || fault == "final-late" {
				deadline = time.Now().Add(700 * time.Millisecond)
			}
			if fault == "final-full" {
				deadline = time.Now().Add(1500 * time.Millisecond)
			}
			var output io.Writer = p.output
			switch fault {
			case "final-short", "final-late":
				output = &preservedCommandFinalOutput{File: p.output, deadline: deadline, late: fault == "final-late", short: 2}
			case "publication-short":
				output = &preservedCommandFinalOutput{File: p.output, deadline: deadline, short: 1}
			case "publication-vanished":
				// The observer is gone before the publication: its write fails.
				if err := p.hostOutput.Close(); err != nil {
					t.Fatal(err)
				}
			}
			p.start(t, preservedCommandNativeArgs(profile.Binding(hosted)), deadline, fault == "exact", output)
			p.send(t, append(raw, '\n'))
			if strings.HasPrefix(fault, "publication-") {
				// No publication reached the observer, so it sent no ACK: the
				// captured transition is fenced and nothing follows.
				// The failed write ends the exchange at once; the command never
				// waits for an ACK of a publication it did not deliver.
				if terminal := p.finish(t, 1); terminal.elapsed > time.Second {
					t.Fatal("an undelivered publication waited for its ACK", terminal.elapsed)
				}
				if fault == "publication-short" {
					if remaining, err := io.ReadAll(p.reader); err != nil || len(remaining) != 0 {
						t.Fatal("a short publication delivered bytes", err, len(remaining))
					}
				}
				requireOnlyCapturedAndFenced(t, profile.Binding(hosted))
				requirePreservedArchiveAndPending(t, ctx, in, oldChat, archiveBefore)
				return
			}
			line, err := p.reader.ReadBytes('\n')
			if err != nil {
				t.Fatal("prepared publication unavailable", err)
			}
			var prepared struct {
				Schema      string              `json:"schema"`
				BuildID     string              `json:"buildId"`
				Publication handoff.Publication `json:"publication"`
			}
			if json.Unmarshal(line, &prepared) != nil || prepared.Schema != "farol-preserved-recovery-prepared/1" || prepared.BuildID != BuildID {
				t.Fatal("invalid prepared envelope")
			}
			publication := prepared.Publication
			binding := publication.Binding
			if publication.HandoffID != in.Selection.OperationID || publication.ReceiptDigest == ([32]byte{}) || binding.ProfileID != hosted.ProfileID || binding.BuildID != BuildID || binding.BackendGeneration != in.Selection.Next.BackendGeneration || binding.HostLifetimeID != in.Selection.HostLifetimeID || binding.ChildLaunchID != in.Selection.ChildLaunchID || binding.ParentRoot != in.Selection.Current.ParentRoot || binding.ChatRoot == in.Selection.Current.ChatRoot {
				t.Fatal("publication crossed selected identity")
			}
			var fresh unix.Stat_t
			if unix.Lstat(filepath.Join(hosted.Root, "chat"), &fresh) != nil || binding.ChatRoot != (journal.Root{Device: uint64(fresh.Dev), Inode: fresh.Ino, OwnerUID: fresh.Uid}) {
				t.Fatal("publication did not name actual fresh Chat root")
			}
			if fault == "changed-digest" {
				publication.ReceiptDigest[0]++
			}
			if fault == "changed-binding" {
				publication.Binding.ChildLaunchID = "different-child"
			}
			ackRaw, err := json.Marshal(struct{ Publication handoff.Publication }{publication})
			if err != nil {
				t.Fatal(err)
			}
			switch fault {
			case "ack-limit":
				ackRaw = append(ackRaw, bytes.Repeat([]byte(" "), 4095-len(ackRaw))...)
			case "case":
				ackRaw = bytes.Replace(ackRaw, []byte("Publication"), []byte("publication"), 1)
			case "nested-case":
				ackRaw = bytes.Replace(ackRaw, []byte("ChildLaunchID"), []byte("childLaunchId"), 1)
			case "duplicate":
				ackRaw = append([]byte(`{"Publication":{},`), ackRaw[1:]...)
			case "unknown":
				ackRaw = append([]byte(`{"Unknown":true,`), ackRaw[1:]...)
			case "extra-value":
				ackRaw = append(ackRaw, []byte(" {}")...)
			case "oversize":
				ackRaw = append(ackRaw, bytes.Repeat([]byte(" "), 4096-len(ackRaw))...)
			case "missing-handoff-id":
				// Natively every publication field is nonzero, so this missing
				// field is also a crossed ACK; the adapter tests tell them apart.
				var fields map[string]map[string]json.RawMessage
				if err := json.Unmarshal(ackRaw, &fields); err != nil {
					t.Fatal(err)
				}
				delete(fields["Publication"], "HandoffID")
				if ackRaw, err = json.Marshal(fields); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasPrefix(fault, "receipt-") {
				ackRaw = bytes.TrimSuffix(malformedReceiptACK(t, publication, fault), []byte("\n"))
			}
			if strings.HasPrefix(fault, "owner-") {
				ackRaw = []byte(withMalformedOwner(t, string(ackRaw), publication, fault))
			}
			if fault == "final-vanished" {
				// The observer leaves after its ACK, before the final line.
				p.release(t, p.hostOutput)
			}
			if fault == "final-full" {
				fillPreservedCommandPipe(t, p.output)
			}
			if fault == "lost" {
				p.release(t, p.hostInput)
			} else if fault == "late" {
				// The original ACK frame remains incomplete on the open pipe until
				// its original deadline; no buffered/stored ACK or replay is used.
				p.send(t, ackRaw[:len(ackRaw)-1])
			} else {
				p.send(t, append(ackRaw, '\n'))
			}
			success := fault == "exact" || fault == "omitted-profile-limit" || fault == "ack-limit" || fault == "omitted-handoff-digest"
			// These failed after the ACK was durable: the final line was lost.
			finalFailure := fault == "final-short" || fault == "final-late" || fault == "final-vanished" || fault == "final-full"
			wantCode := 1
			if success {
				wantCode = 0
			}
			terminal := p.finish(t, wantCode)
			if (fault == "late" || fault == "final-late") && terminal.elapsed < 650*time.Millisecond {
				t.Fatal("deadline case did not reach original deadline")
			}
			if fault == "final-full" && time.Until(deadline) > 0 {
				t.Fatal("a full observer did not hold the final line to the original deadline")
			}
			var remaining []byte
			if fault != "final-vanished" && fault != "final-full" {
				remaining, err = io.ReadAll(p.reader)
				if err != nil {
					t.Fatal("original output terminal unavailable", err)
				}
			}
			var envelopeDigest string
			if success {
				var acknowledged struct {
					Schema          string                          `json:"schema"`
					BuildID         string                          `json:"buildId"`
					Acknowledgement wire.CoreRetirementAcknowledged `json:"acknowledgement"`
				}
				if json.Unmarshal(remaining, &acknowledged) != nil || bytes.Count(remaining, []byte("\n")) != 1 || acknowledged.Schema != "farol-preserved-recovery-acknowledged/1" || acknowledged.BuildID != BuildID || acknowledged.Acknowledgement.HandoffId != publication.HandoffID || acknowledged.Acknowledgement.ReceiptDigest != hex.EncodeToString(publication.ReceiptDigest[:]) || len(acknowledged.Acknowledgement.AckDigest) != 64 {
					t.Fatal("acknowledged envelope did not correlate exact publication")
				}
				envelopeDigest = acknowledged.Acknowledgement.AckDigest
			} else if !finalFailure && len(remaining) != 0 {
				t.Fatal("unconfirmed ACK emitted success")
			}
			// Every unsuccessful exchange whose ACK was not delivered leaves only
			// the captured transition and the fence. A delivered ACK is durable
			// before the final line: the successes and the final failures leave
			// the store open at HOST_ACKNOWLEDGED, and a success names its head.
			if !success && !finalFailure {
				requireOnlyCapturedAndFenced(t, profile.Binding(hosted))
			} else if head := requireHostAcknowledged(t, profile.Binding(hosted), publication); success && envelopeDigest != hex.EncodeToString(head[:]) {
				t.Fatal("acknowledged envelope did not name the durable head", envelopeDigest)
			}
			requirePreservedArchiveAndPending(t, ctx, in, oldChat, archiveBefore)
			// Command success still lacks the real host terminal/marker handoff.
			beforeWriter := recoverySnapshot(t, hosted.Root)
			writer, err := NewNativeRuntime(context.Background(), NativeLaunch{Profile: profile.Binding(hosted), OwnerID: in.OwnerID, ComputerID: in.ComputerID, Home: filepath.Dir(workspace), StoreMode: "open", HostLifetimeID: "withheld-host", ChildLaunchID: "withheld-child", PreviousHostDrainConfirmed: true, SettingsMutations: true}, "withheld-generation", BuildID)
			if writer != nil {
				writer.Close()
				t.Fatal("pending maintenance published a normal writer")
			}
			if err == nil || !reflect.DeepEqual(beforeWriter, recoverySnapshot(t, hosted.Root)) {
				t.Fatal("normal writer was not refused without changes", err)
			}
			fileAfter, err := os.ReadFile(filepath.Join(workspace, "note.md"))
			if err != nil || !bytes.Equal(fileBefore, fileAfter) {
				t.Fatal("actual retained File edit changed", err)
			}
			for name, value := range computerBefore {
				if strings.HasPrefix(name, "/computer/") || strings.HasPrefix(name, "/task/") {
					if beforeWriter[name] != value {
						t.Fatal("Computer/Task custody changed", name)
					}
				}
			}
			t.Log("original archive exact; full selected pending exact; normal writer withheld; no terminal recorded")
		})
	}
}

// requireHostAcknowledged reads the fresh Chat's handoff store after the
// command joined. A delivered host ACK leaves it open at HOST_ACKNOWLEDGED for
// exactly the publication and its ACK, under a nonzero head digest, which it
// returns.
func requireHostAcknowledged(t *testing.T, profile profile.Binding, publication handoff.Publication) [32]byte {
	t.Helper()
	head, err := emptyRecoveryNewHead(t, profile)
	if err != nil {
		t.Fatal("a delivered ACK left no open handoff store", err)
	}
	r := head.Record
	if r.Stage != handoff.Acknowledged || r.Publication != publication || r.ACK == nil || *r.ACK != (handoff.ACK{Publication: publication}) || head.Digest == ([32]byte{}) {
		t.Fatalf("fresh handoff head is %s for %+v with ACK %+v, digest %x", r.Stage, r.Publication, r.ACK, head.Digest)
	}
	return head.Digest
}

// requirePreservedArchiveAndPending requires the old Chat archived unchanged
// and the permanent pending intent holding the complete original selection.
func requirePreservedArchiveAndPending(t *testing.T, ctx context.Context, in preservedProfileInspectionInput, oldChat profile.Root, archiveBefore map[string]emptyRecoveryFile) {
	t.Helper()
	oldChat.Path = filepath.Join(in.Profile.Root, "chat-retired-"+in.Selection.OperationID)
	archiveAfter, err := emptyRecoveryArchiveFiles(ctx, oldChat)
	if err != nil || !reflect.DeepEqual(archiveBefore, archiveAfter) {
		t.Fatal("original nonempty/UNKNOWN archive changed", err)
	}
	pendingRaw, err := os.ReadFile(emptyRecoveryPendingPath(in.Profile.Root))
	if err != nil || !preservedPendingExact(pendingRaw, in) || refusePendingEmptyRecovery(in.Profile) == nil {
		t.Fatalf("permanent pending lost full original selection/mutations/digests: %v\n got %s", err, pendingRaw)
	}
}

// preservedPendingExact reports whether a persisted pending intent is
// byte for byte the complete canonical encoding of in, every zero-valued
// field included. Decoding would read an omitted field as its zero value.
func preservedPendingExact(raw []byte, in preservedProfileInspectionInput) bool {
	want, err := json.Marshal(in)
	return err == nil && bytes.Equal(raw, want)
}

// The witness refuses an intent that decodes to the same selection but is not
// its complete encoding: a missing zero HandoffDigest, a reordered field or
// extra whitespace. The B-C2-HANDOFF case still selects with that field
// omitted from its input; only the persisted intent must carry it.
func TestPreservedPendingWitnessRequiresTheCompleteCanonicalEncoding(t *testing.T) {
	in := preservedProfileInspectionInput{Profile: recovery.RecoveryProfile{ProfileID: "p1", Root: "/private/tmp/Farol Dev/farol-state/go-core", Device: 1, Inode: 2}, OwnerID: "owner", ComputerID: "computer", AccessDigest: [32]byte{9}, Selection: store.PreservedRecoverySelection{OperationID: "operation", LifecycleDigest: [32]byte{2}, ResultsDigest: [32]byte{3}}}
	canonical, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if !preservedPendingExact(canonical, in) {
		t.Fatal("the canonical intent was refused")
	}
	field := []byte(`"HandoffDigest":` + zeroDigestJSON + `,`)
	missing := bytes.Replace(canonical, field, nil, 1)
	var decoded preservedProfileInspectionInput
	if bytes.Equal(missing, canonical) || json.Unmarshal(missing, &decoded) != nil || !reflect.DeepEqual(decoded, in) {
		t.Fatal("fixture: the intent without HandoffDigest must decode to the same selection")
	}
	for name, raw := range map[string][]byte{
		"missing HandoffDigest": missing,
		"trailing newline":      append(append([]byte(nil), canonical...), '\n'),
		"spaced":                bytes.Replace(canonical, []byte(`":`), []byte(`": `), 1),
	} {
		if preservedPendingExact(raw, in) {
			t.Errorf("%s intent passed the witness", name)
		}
	}
}

// fillPreservedCommandPipe fills an actual pipe through its write end without
// File.Fd (which changes Go poller behavior), so the next write blocks.
func fillPreservedCommandPipe(t *testing.T, w *os.File) {
	t.Helper()
	rawFD, err := w.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	full := false
	var fillErr error
	if err := rawFD.Control(func(fd uintptr) {
		if fillErr = unix.SetNonblock(int(fd), true); fillErr != nil {
			return
		}
		for n := 0; n < 1024; n++ {
			_, fillErr = unix.Write(int(fd), bytes.Repeat([]byte("x"), 4096))
			if fillErr == unix.EAGAIN {
				full, fillErr = true, nil
				return
			}
			if fillErr != nil {
				return
			}
		}
	}); err != nil || fillErr != nil || !full {
		t.Fatal("actual pipe backpressure unavailable", err, fillErr, full)
	}
}

// The publication uses a real pipe; only final-write fault injection differs.
// This supplements, rather than qualifies, the real native pipe exchanges.
type preservedCommandFinalOutput struct {
	*os.File
	deadline time.Time
	late     bool
	// short is the write (1 the publication, 2 the final line) that is
	// faulted: late, or else reported one byte short with nothing written.
	short  int
	writes int
}

func (w *preservedCommandFinalOutput) Write(raw []byte) (int, error) {
	w.writes++
	if w.writes == w.short {
		if w.late {
			time.Sleep(time.Until(w.deadline) + time.Millisecond)
			return w.File.Write(raw)
		}
		return len(raw) - 1, nil
	}
	return w.File.Write(raw)
}

func TestPreservedProfileCommandNativeBlockedRequestUsesOriginalPipeDeadline(t *testing.T) {
	p := newPreservedCommandPipe(t)
	p.start(t, preservedCommandArgs(), time.Now().Add(100*time.Millisecond), false, p.output)
	p.send(t, []byte("{"))
	terminal := p.finish(t, 1)
	if terminal.elapsed < 90*time.Millisecond {
		t.Fatal("incomplete request did not await original read deadline")
	}
}

func TestPreservedProfileCommandNativeUnsupportedFileBeforeEffects(t *testing.T) {
	in, workspace := preservedProfileFixture(t, true)
	before := recoverySnapshot(t, in.Profile.Root)
	file, err := os.Open(filepath.Join(workspace, "note.md"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var diagnostics bytes.Buffer
	if code := runPreservedProfilePreparation(preservedCommandNativeArgs(profile.Binding(in.Profile)), file, preservedCommandUntouched{}, &diagnostics); code != 2 || !reflect.DeepEqual(before, recoverySnapshot(t, in.Profile.Root)) {
		t.Fatal("regular file stream reached preparation", code)
	}
}

func TestPreservedProfileCommandNativeBlockedPublicationKeepsPendingAndArchive(t *testing.T) {
	in, _ := preservedProfileFixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var oldChat profile.Root
	var before map[string]emptyRecoveryFile
	if err := inspectPreservedProfile(ctx, in, func(v preservedProfileInspection) error {
		oldChat = profile.Root(v.Chat)
		var err error
		before, err = emptyRecoveryArchiveFiles(ctx, oldChat)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	p := newPreservedCommandPipe(t)
	fillPreservedCommandPipe(t, p.output)
	request := in
	request.Profile = recovery.RecoveryProfile{}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	p.start(t, preservedCommandNativeArgs(profile.Binding(in.Profile)), time.Now().Add(700*time.Millisecond), false, p.output)
	p.send(t, append(raw, '\n'))
	terminal := p.finish(t, 1)
	if terminal.elapsed < 650*time.Millisecond {
		t.Fatal("publication write did not await original deadline")
	}
	oldChat.Path = filepath.Join(in.Profile.Root, "chat-retired-"+in.Selection.OperationID)
	after, err := emptyRecoveryArchiveFiles(ctx, oldChat)
	if err != nil || !reflect.DeepEqual(before, after) || refusePendingEmptyRecovery(in.Profile) == nil {
		t.Fatal("blocked publication lost archive/pending", err)
	}
	t.Log("blocked publication: original archive exact; pending retained; command goroutine joined")
}

func TestPreservedProfileCommandNativeRejectsChangedIndependentSelectionsWithoutEffects(t *testing.T) {
	for _, changed := range []string{"access-digest", "mutation-digest", "handoff-digest", "selected-profile"} {
		t.Run(changed, func(t *testing.T) {
			in, _ := preservedProfileFixture(t, true)
			before := recoverySnapshot(t, in.Profile.Root)
			hosted := in.Profile
			in.Profile = recovery.RecoveryProfile{}
			switch changed {
			case "access-digest":
				in.AccessDigest[0]++
			case "mutation-digest":
				in.Mutations[0].SHA256 = strings.Repeat("0", 64)
			case "handoff-digest":
				in.Selection.HandoffDigest[0]++
			case "selected-profile":
				in.Selection.Next.ProfileID = "different-selected-profile"
			}
			raw, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			p := newPreservedCommandPipe(t)
			p.start(t, preservedCommandNativeArgs(profile.Binding(hosted)), time.Now().Add(3*time.Second), false, p.output)
			p.send(t, append(raw, '\n'))
			p.finish(t, 1)
			output, err := io.ReadAll(p.reader)
			if err != nil || len(output) != 0 || !reflect.DeepEqual(before, recoverySnapshot(t, hosted.Root)) {
				t.Fatal("changed selection reached effects/publication", err)
			}
			if _, err := os.Lstat(emptyRecoveryPendingPath(hosted.Root)); !os.IsNotExist(err) {
				t.Fatal("changed selection created pending", err)
			}
		})
	}
}

// Real native command/FS with controlled browser, Settings and initiating host;
// this is not Electron or installed proof.
func TestPreservedProfileCommandNativeRejectsNoncanonicalOwnerBindingsBeforeEffects(t *testing.T) {
	for _, fault := range []string{"omitted-connector", "empty-connector", "partial-connector"} {
		t.Run(fault, func(t *testing.T) {
			in, workspace := preservedProfileFixture(t, true)
			if len(in.Mutations) != 1 || in.Mutations[0].Binding.Identity.Scope != domain.ScopeOwnerSettings || !reflect.DeepEqual(in.Mutations[0].Binding.Connector, recovery.ComputerConnectorOrigin{}) {
				t.Fatal("fixture did not retain its owner-settings mutation with zero Connector")
			}
			hosted := in.Profile
			request := in
			request.Profile = recovery.RecoveryProfile{}
			raw, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			var mutations []map[string]json.RawMessage
			if err := json.Unmarshal(fields["Mutations"], &mutations); err != nil || len(mutations) != 1 {
				t.Fatal("serialized owner mutation missing", err)
			}
			var binding map[string]json.RawMessage
			if err := json.Unmarshal(mutations[0]["Binding"], &binding); err != nil {
				t.Fatal(err)
			}
			if _, ok := binding["Connector"]; !ok {
				t.Fatal("canonical Go binding omitted Connector")
			}
			switch fault {
			case "omitted-connector":
				delete(binding, "Connector")
			case "empty-connector":
				binding["Connector"] = json.RawMessage(`{}`)
			case "partial-connector":
				binding["Connector"] = json.RawMessage(`{"SessionID":""}`)
			}
			mutations[0]["Binding"], err = json.Marshal(binding)
			if err != nil {
				t.Fatal(err)
			}
			fields["Mutations"], err = json.Marshal(mutations)
			if err != nil {
				t.Fatal(err)
			}
			raw, err = json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			var decoded preservedProfileInspectionInput
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(decoded.Mutations, in.Mutations) || !reflect.DeepEqual(decoded, request) {
				t.Fatal("noncanonical Connector changed the actual typed selection or mutations")
			}
			decoded.Profile = hosted
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			visits := 0
			if err := inspectPreservedProfile(ctx, decoded, func(v preservedProfileInspection) error {
				visits++
				if v.Mutations == nil || len(v.Mutations.Retained) != 1 || !v.Results.Unresolved || !v.Plan.RetainsUnresolvedResults {
					t.Fatal("typed inspection lost the retained mutation or UNKNOWN results")
				}
				return nil
			}); err != nil || visits != 1 {
				t.Fatal("canonical typed inspection refused the unchanged mutation binding", err, visits)
			}
			before := snapshotPreservedObservationTree(t, hosted.Root)
			workBefore := snapshotPreservedObservationTree(t, workspace)
			p := newPreservedCommandPipe(t)
			p.start(t, preservedCommandNativeArgs(profile.Binding(hosted)), time.Now().Add(3*time.Second), true, p.output)
			p.send(t, append(raw, '\n'))
			p.finish(t, 2)
			output, err := io.ReadAll(p.reader)
			if err != nil || len(output) != 0 {
				t.Fatal("noncanonical binding reached stdout publication", err)
			}
			for _, path := range []string{emptyRecoveryPendingPath(hosted.Root), filepath.Join(hosted.Root, "chat-retired-"+in.Selection.OperationID)} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatal("noncanonical binding created pending intent or selected archive", path, err)
				}
			}
			unchangedPreservedObservationTree(t, hosted.Root, before)
			unchangedPreservedObservationTree(t, workspace, workBefore)
		})
	}
}
