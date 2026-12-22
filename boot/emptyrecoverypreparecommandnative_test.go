//go:build darwin

package boot

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	chatport "github.com/legrch/farol/modules/chat/app/port"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	"github.com/legrch/farol/pkg/profile"
)

// Synchronous pipe-shaped host fixture: production command, actual native
// stores, separate ACK after publication. No real process/host qualification.
type emptyRecoveryCommandPeer struct {
	input        *bytes.Reader
	ack          *bytes.Reader
	out          bytes.Buffer
	wrong        bool
	publications int
}

func (p *emptyRecoveryCommandPeer) SetReadDeadline(time.Time) error  { return nil }
func (p *emptyRecoveryCommandPeer) SetWriteDeadline(time.Time) error { return nil }

func (p *emptyRecoveryCommandPeer) Read(b []byte) (int, error) {
	if p.input.Len() > 0 {
		return p.input.Read(b)
	}
	if p.ack == nil {
		return 0, io.EOF
	}
	return p.ack.Read(b)
}

func TestNativeEmptyRecoveryPreparationDeadlineUnwindsOwnedPipes(t *testing.T) {
	for _, blocked := range []string{"ack", "publication"} {
		t.Run(blocked, func(t *testing.T) {
			in := emptyRecoveryFixture(t)
			profile := in.Profile
			in.Profile = emptyRecoveryProfile{}
			raw, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			input, hostInput, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			defer hostInput.Close()
			hostOutput, output, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer hostOutput.Close()
			defer output.Close()
			if blocked == "publication" {
				// File.Fd switches a pollable pipe to blocking mode. Control keeps
				// the SAME owned descriptor registered for real deadline cancellation.
				raw, err := output.SyscallConn()
				if err != nil {
					t.Fatal(err)
				}
				full := false
				var fillErr error
				if err := raw.Control(func(fd uintptr) {
					if fillErr = unix.SetNonblock(int(fd), true); fillErr != nil {
						return
					}
					for n := 0; n < 1024; n++ {
						_, fillErr = unix.Write(int(fd), bytes.Repeat([]byte("x"), 4096))
						if fillErr == unix.EAGAIN {
							full = true
							fillErr = nil
							return
						}
						if fillErr != nil {
							return
						}
					}
				}); err != nil {
					t.Fatal(err)
				}
				if fillErr != nil {
					t.Fatal(fillErr)
				}
				if !full {
					t.Fatal("output pipe did not reach backpressure")
				}
			}
			args := []string{"--profile", profile.ProfileID, "--profile-root", profile.Root, "--profile-device", strconv.FormatUint(profile.Device, 10), "--profile-inode", strconv.FormatUint(profile.Inode, 10), "--expected-build", BuildID}
			result := make(chan int, 1)
			started := time.Now()
			joined := false
			defer func() {
				input.Close()
				output.Close()
				if !joined {
					select {
					case <-result:
					case <-time.After(3 * time.Second):
						t.Error("original command lifetime unconfirmed")
					}
				}
			}()
			var diagnostics bytes.Buffer
			go func() {
				result <- runEmptyRecoveryPreparationDeadline(args, input, output, &diagnostics, time.Now().Add(500*time.Millisecond))
			}()
			if _, err := hostInput.Write(append(raw, '\n')); err != nil {
				t.Fatal(err)
			}
			if blocked == "ack" {
				if err := hostOutput.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
					t.Fatal(err)
				}
				if _, err := bufio.NewReader(hostOutput).ReadString('\n'); err != nil {
					t.Fatal("publication unavailable", err)
				}
				// Keep input OPEN and provide no complete ACK line.
				if _, err := hostInput.Write([]byte("{")); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case code := <-result:
				joined = true
				if time.Since(started) < 400*time.Millisecond {
					t.Fatal("blocked IO returned before actual deadline")
				}
				if code != 1 {
					t.Fatal("blocked pipe not refused", code, diagnostics.String())
				}
			case <-time.After(3 * time.Second):
				input.Close()
				output.Close()
				t.Fatal("command retained blocked IO")
			}
			if err := refusePendingEmptyRecovery(profile); err == nil {
				t.Fatal("deadline cleared pending")
			}
			archive := filepath.Join(profile.Root, "chat-retired-"+in.Selection.OperationID)
			for _, name := range []string{"chat-handoff.claim", "chat-lifecycle.claim", "chat-results/chat-results.claim"} {
				fd, err := unix.Open(filepath.Join(archive, name), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
				if err != nil {
					t.Fatal(err)
				}
				lockErr := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
				closeErr := unix.Close(fd)
				if lockErr != nil || closeErr != nil {
					t.Fatal("original claim not released", name, lockErr, closeErr)
				}
			}
		})
	}
}
func (p *emptyRecoveryCommandPeer) Write(b []byte) (int, error) {
	var line struct {
		Publication chatport.HandoffPublication `json:"publication"`
	}
	if json.Unmarshal(b, &line) != nil {
		return 0, io.ErrUnexpectedEOF
	}
	if line.Publication.HandoffID != "" {
		p.publications++
		if p.wrong {
			line.Publication.ReceiptDigest[0]++
		}
		raw, _ := json.Marshal(struct{ Publication chatport.HandoffPublication }{line.Publication})
		p.ack = bytes.NewReader(append(raw, '\n'))
	}
	return p.out.Write(b)
}
func TestNativeEmptyRecoveryPreparationCommandRequiresSeparateExactACK(t *testing.T) {
	for _, wrong := range []bool{false, true} {
		name := "exact"
		if wrong {
			name = "crossed"
		}
		t.Run(name, func(t *testing.T) {
			in := emptyRecoveryFixture(t)
			profile := in.Profile
			in.Profile = emptyRecoveryProfile{}
			raw, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			peer := &emptyRecoveryCommandPeer{input: bytes.NewReader(append(raw, '\n')), wrong: wrong}
			args := []string{"--profile", profile.ProfileID, "--profile-root", profile.Root, "--profile-device", strconv.FormatUint(profile.Device, 10), "--profile-inode", strconv.FormatUint(profile.Inode, 10), "--expected-build", BuildID}
			var diagnostics bytes.Buffer
			code := runEmptyRecoveryPreparation(args, peer, peer, &diagnostics)
			if peer.publications != 1 || (!wrong && code != 0) || (wrong && code != 1) {
				t.Fatal(code, peer.publications, diagnostics.String())
			}
			if err := refusePendingEmptyRecovery(profile); err == nil {
				t.Fatal("private child result settled host/process fence")
			}
		})
	}
}

// Drop just the framing newline. The synthetic peer can still parse the JSON
// and offer an exact ACK, so EOF cannot mask an ignored short publication.
type shortRecoveryOutput struct {
	*emptyRecoveryCommandPeer
	shortAt int
	writes  int
}

func (p *shortRecoveryOutput) Write(b []byte) (int, error) {
	p.writes++
	if p.writes == p.shortAt {
		b = bytes.TrimSuffix(b, []byte{'\n'})
	}
	return p.emptyRecoveryCommandPeer.Write(b)
}

func TestNativeEmptyRecoveryPreparationRejectsShortOutput(t *testing.T) {
	for _, test := range []struct {
		name    string
		shortAt int
	}{
		{"publication", 1},
		{"final acknowledgement", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			in := emptyRecoveryFixture(t)
			profile := in.Profile
			in.Profile = emptyRecoveryProfile{}
			raw, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			peer := &emptyRecoveryCommandPeer{input: bytes.NewReader(append(raw, '\n'))}
			out := &shortRecoveryOutput{emptyRecoveryCommandPeer: peer, shortAt: test.shortAt}
			args := []string{"--profile", profile.ProfileID, "--profile-root", profile.Root, "--profile-device", strconv.FormatUint(profile.Device, 10), "--profile-inode", strconv.FormatUint(profile.Inode, 10), "--expected-build", BuildID}
			var diagnostics bytes.Buffer
			code := runEmptyRecoveryPreparation(args, peer, out, &diagnostics)
			if code != 1 || out.writes != test.shortAt || peer.publications != 1 || peer.ack == nil {
				t.Fatal(code, out.writes, peer.publications, diagnostics.String())
			}
			if bytes.HasSuffix(peer.out.Bytes(), []byte{'\n'}) {
				t.Fatal("fault did not truncate the frame")
			}
			if (test.shortAt == 1 && peer.ack.Len() != int(peer.ack.Size())) || (test.shortAt == 2 && peer.ack.Len() != 0) {
				t.Fatal("host ACK must be consumed only after a complete publication")
			}
			if _, err := os.Lstat(emptyRecoveryPendingPath(profile.Root)); err != nil {
				t.Fatal("pending fence missing", err)
			}
			if err := refusePendingEmptyRecovery(profile); err == nil {
				t.Fatal("short output cleared the host/process fence")
			}
		})
	}
}

// emptyRecoveryScriptedHost is a synchronous host double over the production
// command. It delivers each output write (whole, short or failed), answers a
// delivered publication with answer (nil means no ACK: EOF), and records every
// delivered byte. Fixture limits: no real process, pipe or host qualification.
type emptyRecoveryScriptedHost struct {
	input  *bytes.Reader
	answer func(chatport.HandoffPublication) []byte
	ack    *bytes.Reader
	faults map[int]string
	writes int
	out    bytes.Buffer
}

func (h *emptyRecoveryScriptedHost) SetReadDeadline(time.Time) error  { return nil }
func (h *emptyRecoveryScriptedHost) SetWriteDeadline(time.Time) error { return nil }

func (h *emptyRecoveryScriptedHost) Read(b []byte) (int, error) {
	if h.input.Len() > 0 {
		return h.input.Read(b)
	}
	if h.ack == nil {
		return 0, io.EOF
	}
	return h.ack.Read(b)
}

func (h *emptyRecoveryScriptedHost) Write(b []byte) (int, error) {
	h.writes++
	switch h.faults[h.writes] {
	case "error":
		return 0, unix.EPIPE
	case "short":
		b = bytes.TrimSuffix(b, []byte{'\n'})
	}
	var line struct {
		Publication chatport.HandoffPublication `json:"publication"`
	}
	if json.Unmarshal(b, &line) == nil && line.Publication.HandoffID != "" && h.answer != nil {
		h.ack = bytes.NewReader(h.answer(line.Publication))
	}
	return h.out.Write(b)
}

func emptyRecoveryPreparationArgs(profile profile.Binding) []string {
	return []string{"--profile", profile.ProfileID, "--profile-root", profile.Root, "--profile-device", strconv.FormatUint(profile.Device, 10), "--profile-inode", strconv.FormatUint(profile.Inode, 10), "--expected-build", BuildID}
}

// emptyRecoveryFrame is the selection as the host sends it: no Profile, one line.
func emptyRecoveryFrame(t *testing.T, in emptyRecoveryInspectionInput) (profile.Binding, []byte) {
	t.Helper()
	hosted := in.Profile
	in.Profile = emptyRecoveryProfile{}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return profile.Binding(hosted), append(raw, '\n')
}

func exactEmptyRecoveryACK(p chatport.HandoffPublication) []byte {
	raw, _ := json.Marshal(struct{ Publication chatport.HandoffPublication }{p})
	return append(raw, '\n')
}

// requireOnlyCapturedAndFenced reads the fresh Chat's handoff store after the
// command joined. An undelivered host ACK leaves exactly the captured first
// transition (step 1, ORIGIN_CAPTURED, attempt and commit) and the fence
// marker: no second attempt or commit, so HOST_ACKNOWLEDGED was never
// persisted, and the store refuses to open as unknown.
func requireOnlyCapturedAndFenced(t *testing.T, profile profile.Binding) {
	t.Helper()
	chat := filepath.Join(profile.Root, "chat")
	entries, err := os.ReadDir(chat)
	if err != nil {
		t.Fatal("fresh Chat unavailable", err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "chat-handoff") {
			names = append(names, entry.Name())
		}
	}
	if want := []string{"chat-handoff-0001.attempt", "chat-handoff-0001.commit", "chat-handoff.claim", "chat-handoff.unknown"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("fresh handoff store holds %v, want only the captured transition and the fence %v", names, want)
	}
	raw, err := os.ReadFile(filepath.Join(chat, "chat-handoff-0001.attempt"))
	var first struct{ Stage chatport.HandoffStage }
	if err != nil || json.Unmarshal(raw, &first) != nil || first.Stage != chatport.HandoffCaptured {
		t.Fatalf("first transition is %q, want %q: %v", first.Stage, chatport.HandoffCaptured, err)
	}
	if head, err := emptyRecoveryNewHead(t, profile); err == nil || err.Error() != "CHAT_HANDOFF_STORE_UNKNOWN" {
		t.Fatalf("fresh handoff store is not fenced: %v, %v", head, err)
	}
}

// malformedReceipts name host ACKs whose receipt digest is one of the
// malformedDigestVariants.
var malformedReceipts = []string{"receipt-excess-0", "receipt-excess-255", "receipt-truncated", "receipt-null-element", "receipt-256", "receipt-negative"}

// malformedReceiptACK is the exact ACK line for p with its receipt digest
// rewritten as the named malformed variant.
func malformedReceiptACK(t *testing.T, p chatport.HandoffPublication, variant string) []byte {
	t.Helper()
	return []byte(withMalformedDigest(t, string(exactEmptyRecoveryACK(p)), "ReceiptDigest", p.ReceiptDigest, strings.TrimPrefix(variant, "receipt-")))
}

// The durable head of the new Chat after the command released every claim. A
// host ACK that was not delivered leaves the new handoff store fenced: it
// cannot be reopened as delivered (or at all), only preserved for the host.
func emptyRecoveryNewHead(t *testing.T, hosted profile.Binding) (*chatport.HandoffHead, error) {
	t.Helper()
	q, err := profile.Qualify(hosted)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	_, chat, err := q.Roots()
	if err != nil {
		t.Fatal(err)
	}
	repo, err := handoffrepo.New(context.Background(), handoffRoots(NativeLaunch{Profile: hosted}, chat))
	if err != nil {
		return nil, err
	}
	defer repo.Close()
	head, err := repo.Load(context.Background())
	if err == nil && (head == nil || head.Record == nil) {
		t.Fatal("new head missing")
	}
	return head, err
}

// emptyRecoveryFenced requires the fenced new store, and returns the one
// publication line the command wrote, checked against the selection.
func emptyRecoveryFenced(t *testing.T, profile profile.Binding, in emptyRecoveryInspectionInput, stdout []byte) chatport.HandoffPublication {
	t.Helper()
	if head, err := emptyRecoveryNewHead(t, profile); err == nil || err.Error() != "CHAT_HANDOFF_STORE_UNKNOWN" {
		t.Fatalf("undelivered ACK left an open store: %v, %v", head, err)
	}
	var line struct {
		Publication chatport.HandoffPublication `json:"publication"`
	}
	if err := json.Unmarshal(stdout, &line); err != nil {
		t.Fatal("publication line", err)
	}
	p, s := line.Publication, in.Selection
	if p.HandoffID != s.OperationID || p.Binding.ProfileID != profile.ProfileID || p.Binding.BackendGeneration != s.Next.BackendGeneration || p.Binding.BuildID != BuildID || p.Binding.HostLifetimeID != s.HostLifetimeID || p.Binding.ChildLaunchID != s.ChildLaunchID || p.Binding.ParentRoot != s.Current.ParentRoot || p.Binding.ChatRoot == s.Current.ChatRoot || p.ReceiptDigest == ([32]byte{}) {
		t.Fatalf("publication does not bind the selection: %+v", p)
	}
	return p
}

func emptyRecoveryPreparedLine(p chatport.HandoffPublication) string {
	raw, _ := json.Marshal(p)
	return fmt.Sprintf(`{"schema":"farol-empty-recovery-prepared/1","buildId":%q,"publication":%s}`+"\n", BuildID, raw)
}

func emptyRecoveryAcknowledgedLine(p chatport.HandoffPublication, head [32]byte) string {
	return fmt.Sprintf(`{"schema":"farol-empty-recovery-acknowledged/1","buildId":%q,"acknowledgement":{"handoffId":%q,"receiptDigest":%q,"ackDigest":%q}}`+"\n", BuildID, p.HandoffID, hex.EncodeToString(p.ReceiptDigest[:]), hex.EncodeToString(head[:]))
}

// Publication, then the exact host ACK, then the final acknowledgement: exact
// bytes of both lines, nothing on diagnostics, exit 0, and the ACK durable in
// the new Chat's head while the pending fence stays for the host to complete.
func TestNativeEmptyRecoveryPreparationOutputBytesAndOrder(t *testing.T) {
	for _, installed := range []bool{false, true} {
		t.Run(strconv.FormatBool(installed), func(t *testing.T) {
			run := runEmptyRecoveryPreparation
			var in emptyRecoveryInspectionInput
			if installed {
				in, run = installedEmptyRecoveryFixture(t), runInstalledEmptyRecoveryPreparation
			} else {
				in = emptyRecoveryFixture(t)
			}
			profile, frame := emptyRecoveryFrame(t, in)
			acknowledged := 0
			host := &emptyRecoveryScriptedHost{input: bytes.NewReader(frame), answer: func(p chatport.HandoffPublication) []byte {
				acknowledged++
				return exactEmptyRecoveryACK(p)
			}}
			var diagnostics bytes.Buffer
			if code := run(emptyRecoveryPreparationArgs(profile), host, host, &diagnostics); code != 0 || diagnostics.Len() != 0 || host.writes != 2 || acknowledged != 1 || host.ack.Len() != 0 {
				t.Fatal(code, diagnostics.String(), host.writes, acknowledged)
			}
			head, err := emptyRecoveryNewHead(t, profile)
			if err != nil {
				t.Fatal(err)
			}
			p := head.Record.Publication
			if head.Record.Stage != chatport.HandoffAcknowledged || p.HandoffID != in.Selection.OperationID || p.Binding.BackendGeneration != in.Selection.Next.BackendGeneration {
				t.Fatal("new head", head.Record.Stage, p.HandoffID)
			}
			if want := emptyRecoveryPreparedLine(p) + emptyRecoveryAcknowledgedLine(p, head.Digest); host.out.String() != want {
				t.Fatalf("stdout changed:\n got %q\nwant %q", host.out.String(), want)
			}
			if err := refusePendingEmptyRecovery(profile); err == nil {
				t.Fatal("child result settled the host fence")
			}
		})
	}
}

// A missing, malformed, oversized or crossed host ACK is never delivered: the
// command exits 1 with its one diagnostic after exactly the publication line,
// the new head stays captured (never acknowledged) and the pending fence stays.
func TestNativeEmptyRecoveryPreparationNeverDeliversMissingOrCrossedACK(t *testing.T) {
	marshal := func(v any) []byte { raw, _ := json.Marshal(v); return append(raw, '\n') }
	answers := map[string]func(chatport.HandoffPublication) []byte{
		"eof": nil,
		"no-newline": func(p chatport.HandoffPublication) []byte {
			return bytes.TrimSuffix(exactEmptyRecoveryACK(p), []byte{'\n'})
		},
		"null":  func(chatport.HandoffPublication) []byte { return []byte("null\n") },
		"empty": func(chatport.HandoffPublication) []byte { return []byte("{}\n") },
		"alias": func(p chatport.HandoffPublication) []byte {
			return marshal(struct {
				Publication chatport.HandoffPublication `json:"publication"`
			}{p})
		},
		"unknown-field": func(p chatport.HandoffPublication) []byte {
			return marshal(struct {
				Publication chatport.HandoffPublication
				Delivered   bool
			}{p, true})
		},
		"duplicate": func(p chatport.HandoffPublication) []byte {
			raw, _ := json.Marshal(p)
			return []byte(`{"Publication":` + string(raw) + `,"Publication":` + string(raw) + "}\n")
		},
		"oversize": func(p chatport.HandoffPublication) []byte {
			return append([]byte("{"+strings.Repeat(" ", 4096)), exactEmptyRecoveryACK(p)[1:]...)
		},
		"crossed-receipt": func(p chatport.HandoffPublication) []byte { p.ReceiptDigest[0]++; return exactEmptyRecoveryACK(p) },
		"crossed-handoff": func(p chatport.HandoffPublication) []byte { p.HandoffID += "0"; return exactEmptyRecoveryACK(p) },
		"crossed-binding": func(p chatport.HandoffPublication) []byte {
			p.Binding.ChildLaunchID += "0"
			return exactEmptyRecoveryACK(p)
		},
		"crossed-root": func(p chatport.HandoffPublication) []byte {
			p.Binding.ChatRoot.Inode++
			return exactEmptyRecoveryACK(p)
		},
	}
	for _, variant := range malformedReceipts {
		answers[variant] = func(p chatport.HandoffPublication) []byte { return malformedReceiptACK(t, p, variant) }
	}
	for _, variant := range malformedOwners {
		answers[variant] = func(p chatport.HandoffPublication) []byte {
			return []byte(withMalformedOwner(t, string(exactEmptyRecoveryACK(p)), p, variant))
		}
	}
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			in := emptyRecoveryFixture(t)
			profile, frame := emptyRecoveryFrame(t, in)
			host := &emptyRecoveryScriptedHost{input: bytes.NewReader(frame), answer: answer}
			var diagnostics bytes.Buffer
			if code := runEmptyRecoveryPreparation(emptyRecoveryPreparationArgs(profile), host, host, &diagnostics); code != 1 || diagnostics.String() != "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n" || host.writes != 1 {
				t.Fatal(code, diagnostics.String(), host.writes)
			}
			p := emptyRecoveryFenced(t, profile, in, host.out.Bytes())
			if want := emptyRecoveryPreparedLine(p); host.out.String() != want {
				t.Fatalf("stdout:\n got %q\nwant %q", host.out.String(), want)
			}
			if err := refusePendingEmptyRecovery(profile); err == nil {
				t.Fatal("refusal cleared the host fence")
			}
			requireOnlyCapturedAndFenced(t, profile)
		})
	}
}

// Delivery failures at both output boundaries, apart from successful output.
// At the publication a failed or short write is UNKNOWN with the diagnostic and
// the ACK is never read; at the final acknowledgement the ACK is already
// durable, and the failure exits 1 with no diagnostic.
func TestNativeEmptyRecoveryPreparationDeliveryFailures(t *testing.T) {
	for _, c := range []struct {
		name        string
		at          int
		fault       string
		diagnostics string
	}{
		{"publication-short", 1, "short", "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"},
		{"publication-vanished", 1, "error", "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"},
		{"acknowledgement-short", 2, "short", ""},
		{"acknowledgement-vanished", 2, "error", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := emptyRecoveryFixture(t)
			profile, frame := emptyRecoveryFrame(t, in)
			answered := 0
			host := &emptyRecoveryScriptedHost{input: bytes.NewReader(frame), faults: map[int]string{c.at: c.fault}, answer: func(p chatport.HandoffPublication) []byte {
				answered++
				return exactEmptyRecoveryACK(p)
			}}
			var diagnostics bytes.Buffer
			if code := runEmptyRecoveryPreparation(emptyRecoveryPreparationArgs(profile), host, host, &diagnostics); code != 1 || diagnostics.String() != c.diagnostics || host.writes != c.at {
				t.Fatal(code, diagnostics.String(), host.writes)
			}
			var want string
			switch c.name {
			case "publication-short":
				want = strings.TrimSuffix(emptyRecoveryPreparedLine(emptyRecoveryFenced(t, profile, in, host.out.Bytes())), "\n")
			case "publication-vanished":
				if head, err := emptyRecoveryNewHead(t, profile); err == nil || err.Error() != "CHAT_HANDOFF_STORE_UNKNOWN" {
					t.Fatalf("unpublished handoff left an open store: %v, %v", head, err)
				}
			default:
				// The ACK was delivered and recorded before the final write.
				head, err := emptyRecoveryNewHead(t, profile)
				if err != nil || head.Record.Stage != chatport.HandoffAcknowledged {
					t.Fatal("delivered ACK not durable", err)
				}
				p := head.Record.Publication
				want = emptyRecoveryPreparedLine(p)
				if c.fault == "short" {
					want += strings.TrimSuffix(emptyRecoveryAcknowledgedLine(p, head.Digest), "\n")
				}
			}
			if host.out.String() != want {
				t.Fatalf("stdout:\n got %q\nwant %q", host.out.String(), want)
			}
			if c.at == 1 && (host.ack != nil && host.ack.Len() != int(host.ack.Size())) || c.at == 2 && host.ack.Len() != 0 {
				t.Fatal("ACK consumption", answered)
			}
			if err := refusePendingEmptyRecovery(profile); err == nil {
				t.Fatal("delivery failure cleared the host fence")
			}
		})
	}
}

func emptyRecoveryOpenDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

// Real inherited pipes. The command owns only its pollable duplicates: it
// closes each once (a second close would fail and turn exit 0 into 1), leaks
// none, and never closes the caller's descriptors. A vanished observer, a host
// that closes without an ACK, a full observer and a stalled ACK all exit 1 with
// the one diagnostic.
func TestNativeEmptyRecoveryPreparationOwnsOnlyItsDuplicates(t *testing.T) {
	for _, mode := range []string{"exact", "vanished-observer", "eof", "full-observer", "stalled-ack"} {
		t.Run(mode, func(t *testing.T) {
			in := emptyRecoveryFixture(t)
			profile, frame := emptyRecoveryFrame(t, in)
			input, hostInput, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			defer hostInput.Close()
			hostOutput, output, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer hostOutput.Close()
			defer output.Close()
			if mode == "full-observer" {
				raw, err := output.SyscallConn()
				if err != nil {
					t.Fatal(err)
				}
				var fillErr error
				full := false
				if err := raw.Control(func(fd uintptr) {
					if fillErr = unix.SetNonblock(int(fd), true); fillErr != nil {
						return
					}
					for n := 0; n < 1024 && !full; n++ {
						if _, fillErr = unix.Write(int(fd), bytes.Repeat([]byte("x"), 4096)); fillErr == unix.EAGAIN {
							full, fillErr = true, nil
						}
					}
				}); err != nil || fillErr != nil || !full {
					t.Fatal("observer not full", err, fillErr)
				}
			}
			if mode == "vanished-observer" {
				if err := hostOutput.Close(); err != nil {
					t.Fatal(err)
				}
			}
			deadline := time.Now().Add(10 * time.Second)
			if mode == "full-observer" || mode == "stalled-ack" {
				deadline = time.Now().Add(500 * time.Millisecond)
			}
			before := emptyRecoveryOpenDescriptors(t)
			var diagnostics bytes.Buffer
			result := make(chan int, 1)
			go func() {
				result <- runEmptyRecoveryPreparationDeadline(emptyRecoveryPreparationArgs(profile), input, output, &diagnostics, deadline)
			}()
			if _, err := hostInput.Write(frame); err != nil {
				t.Fatal(err)
			}
			var stdout []byte
			if mode == "exact" || mode == "eof" || mode == "stalled-ack" {
				if err := hostOutput.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
					t.Fatal(err)
				}
				reader := bufio.NewReader(hostOutput)
				line, err := reader.ReadBytes('\n')
				if err != nil {
					t.Fatal("publication unavailable", err)
				}
				stdout = append(stdout, line...)
				var published struct {
					Publication chatport.HandoffPublication `json:"publication"`
				}
				if err := json.Unmarshal(line, &published); err != nil {
					t.Fatal(err)
				}
				switch mode {
				case "exact":
					_, err = hostInput.Write(exactEmptyRecoveryACK(published.Publication))
				case "eof":
					// The host's own end leaves the count; the command's must too.
					err = hostInput.Close()
					before--
				case "stalled-ack":
					_, err = hostInput.Write([]byte("{"))
				}
				if err != nil {
					t.Fatal(err)
				}
				if mode == "exact" {
					line, err = reader.ReadBytes('\n')
					if err != nil {
						t.Fatal("final acknowledgement unavailable", err)
					}
					stdout = append(stdout, line...)
				}
			}
			var code int
			select {
			case code = <-result:
			case <-time.After(15 * time.Second):
				t.Fatal("command retained blocked IO")
			}
			if after := emptyRecoveryOpenDescriptors(t); after > before {
				t.Fatalf("descriptors leaked: %d -> %d", before, after)
			}
			for name, f := range map[string]*os.File{"stdin": input, "stdout": output} {
				if _, err := f.Stat(); err != nil {
					t.Fatalf("caller's %s closed: %v", name, err)
				}
			}
			want, wantDiagnostics := 1, "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"
			if mode == "exact" {
				want, wantDiagnostics = 0, ""
			}
			if code != want || diagnostics.String() != wantDiagnostics {
				t.Fatal(code, diagnostics.String())
			}
			switch mode {
			case "exact":
				head, err := emptyRecoveryNewHead(t, profile)
				if err != nil {
					t.Fatal(err)
				}
				p := head.Record.Publication
				if head.Record.Stage != chatport.HandoffAcknowledged || string(stdout) != emptyRecoveryPreparedLine(p)+emptyRecoveryAcknowledgedLine(p, head.Digest) {
					t.Fatalf("stage %s, stdout %q", head.Record.Stage, stdout)
				}
			case "eof", "stalled-ack":
				if p := emptyRecoveryFenced(t, profile, in, stdout); string(stdout) != emptyRecoveryPreparedLine(p) {
					t.Fatalf("stdout %q", stdout)
				}
			default:
				if head, err := emptyRecoveryNewHead(t, profile); err == nil || err.Error() != "CHAT_HANDOFF_STORE_UNKNOWN" {
					t.Fatalf("undelivered publication left an open store: %v, %v", head, err)
				}
			}
		})
	}
}
