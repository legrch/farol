//go:build unix

package command_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
)

// Without the native fixture, the nine commands that refuse every pre-effect
// input in the same way (see command_test.go) still differ in how far a
// well-formed frame of their own schema travels. This matrix feeds each of them
// the minimal frame of every schema and records what came back. A frame of the
// command's own schema passes the decoder and reaches its profile qualification
// at a /nonexistent root, which fails with that command's own diagnostic; a
// foreign frame is refused earlier by the canonical-field check (exit 2, no
// bytes). Nothing is created, read or opened outside /nonexistent, and
// the descriptor commands are never given a valid build id, which would
// make it read descriptor 3.

const matrixRoot = "/nonexistent"

// matrixInput is a deadline-capable stdin that counts what the command consumed.
type matrixInput struct {
	reader    *bytes.Reader
	consumed  int
	deadlines int
}

func (s *matrixInput) Read(p []byte) (int, error) {
	n, err := s.reader.Read(p)
	s.consumed += n
	return n, err
}
func (*matrixInput) Close() error                      { return nil }
func (s *matrixInput) SetReadDeadline(time.Time) error { s.deadlines++; return nil }

type matrixOutput struct{ bytes.Buffer }

func (*matrixOutput) Close() error                     { return nil }
func (*matrixOutput) SetWriteDeadline(time.Time) error { return nil }

func matrixFrames() []struct{ name, frame string } {
	zero := "[" + strings.TrimSuffix(strings.Repeat("0,", 32), ",") + "]"
	return []struct{ name, frame string }{
		// preserved: Selection.ResultsDigest exists only in its selection type.
		{"preserved", `{"Selection":{"ResultsDigest":` + zero + `}}`},
		// empty: Selection.HeadDigest exists only in the empty selection type.
		{"empty", `{"Selection":{"HeadDigest":` + zero + `}}`},
		{"installed-empty", `{"InstalledEmpty":true,"Selection":{"HeadDigest":` + zero + `}}`},
		// prepared: the empty input wrapped as Original.
		{"prepared", `{"Original":{"Selection":{"HeadDigest":` + zero + `}}}`},
		{"bare", `{}`},
	}
}

type matrixCell struct {
	code        int
	diagnostics string
}

const (
	matrixObserved = "PRESERVED_PROFILE_OBSERVATION_UNCONFIRMED\n"
	matrixPreserve = "PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"
	matrixEmpty    = "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"
	matrixPrepared = "PREPARED_EMPTY_INSPECTION_REFUSED\n"
)

var (
	invalidInterrupted = matrixCell{2, "INTERRUPTED_DOWNLOAD_INPUT_INVALID\n"}
	invalidPublication = matrixCell{2, "LOCAL_RECORD_INPUT_INVALID\n"}
	invalidSettlement  = matrixCell{2, "LOCAL_DOWNLOAD_SETTLEMENT_INPUT_INVALID\n"}
	invalidRetirement  = matrixCell{2, "LOCAL_DOWNLOAD_INPUT_INVALID\n"}
	invalidExtraction  = matrixCell{2, "UPDATE_EXTRACTION_INPUT_INVALID\n"}
	invalidPlacement   = matrixCell{2, "UPDATE_PLACEMENT_INPUT_INVALID\n"}
	matrixForeign      = matrixCell{2, ""}
	// Frames in matrixFrames order: preserved, empty, installed-empty, prepared, bare.
	matrixWant = map[string]struct {
		root      string
		deadlines int
		reads     bool
		cells     [5]matrixCell
	}{
		"discover-preserved-profile": {applicationDevRoot, 1, true, [5]matrixCell{{1, matrixObserved}, matrixForeign, matrixForeign, matrixForeign, {1, matrixObserved}}},
		"observe-preserved-profile":  {applicationDevRoot, 1, true, [5]matrixCell{{1, matrixObserved}, matrixForeign, matrixForeign, matrixForeign, {1, matrixObserved}}},
		"prepare-preserved-recovery": {applicationDevRoot, 1, true, [5]matrixCell{{1, matrixPreserve}, matrixForeign, matrixForeign, matrixForeign, {1, matrixPreserve}}},
		"prepare-empty-recovery":     {applicationDevRoot, 1, true, [5]matrixCell{matrixForeign, {1, matrixEmpty}, matrixForeign, matrixForeign, {1, matrixEmpty}}},
		// The installed preparation insists on an explicit installed flag.
		"prepare-installed-empty-recovery": {applicationInstalledRoot, 1, true, [5]matrixCell{matrixForeign, matrixForeign, {1, matrixEmpty}, matrixForeign, matrixForeign}},
		// Reads to EOF without a read deadline.
		"inspect-prepared-empty-recovery": {applicationDevRoot, 0, true, [5]matrixCell{matrixForeign, matrixForeign, matrixForeign, {1, matrixPrepared}, {1, matrixPrepared}}},
		// Takes no stdin: every frame is left unread.
		"publish-installed-slot-binding": {"", 0, false, [5]matrixCell{matrixForeign, matrixForeign, matrixForeign, matrixForeign, matrixForeign}},
		"place-verified-update":          {"", 0, false, [5]matrixCell{invalidPlacement, invalidPlacement, invalidPlacement, invalidPlacement, invalidPlacement}},
		"publish-local-record":           {"", 0, false, [5]matrixCell{invalidPublication, invalidPublication, invalidPublication, invalidPublication, invalidPublication}},
		"retire-interrupted-download":    {"", 0, false, [5]matrixCell{invalidInterrupted, invalidInterrupted, invalidInterrupted, invalidInterrupted, invalidInterrupted}},
		"settle-local-download":          {"", 0, false, [5]matrixCell{invalidSettlement, invalidSettlement, invalidSettlement, invalidSettlement, invalidSettlement}},
		"retire-local-download":          {"", 0, false, [5]matrixCell{invalidRetirement, invalidRetirement, invalidRetirement, invalidRetirement, invalidRetirement}},
		"discard-verified-extraction":    {"", 0, false, [5]matrixCell{invalidExtraction, invalidExtraction, invalidExtraction, invalidExtraction, invalidExtraction}},
	}
)

func matrixArgs(t *testing.T, command, root string) []string {
	t.Helper()
	args := applicationBinding(root)
	if command == "publish-installed-slot-binding" || command == "place-verified-update" || command == "discard-verified-extraction" || command == "retire-local-download" || command == "settle-local-download" || command == "publish-local-record" || command == "retire-interrupted-download" {
		// A build id that is not this binary's: refused before descriptor 3.
		build := strings.Repeat("0", 64)
		if build == boot.BuildID {
			t.Fatal("the build id of this binary would make the command read descriptor 3")
		}
		args = []string{"--build-id", build}
		if command == "place-verified-update" || command == "settle-local-download" {
			args = append(args, "--ready-sha256", strings.Repeat("a", 64))
		}
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "/") && !strings.HasPrefix(arg, matrixRoot+"/") {
			t.Fatalf("argument %q is outside %s", arg, matrixRoot)
		}
	}
	return append([]string{command}, args...)
}

func matrixRun(t *testing.T, command, root, frame string) (matrixCell, *matrixInput, string) {
	t.Helper()
	in := &matrixInput{reader: bytes.NewReader([]byte(frame + "\n"))}
	out := &matrixOutput{}
	var diagnostics bytes.Buffer
	code := boot.Run(matrixArgs(t, command, root), in, out, &diagnostics)
	return matrixCell{code, diagnostics.String()}, in, out.String()
}

func TestApplicationRunTellsTheSharedRefusalCommandsApartByTheirOwnInput(t *testing.T) {
	if _, err := os.Stat(matrixRoot); !errors.Is(err, os.ErrNotExist) {
		t.Skip(matrixRoot + " exists; the matrix needs it absent")
	}
	for command, want := range matrixWant {
		for i, frame := range matrixFrames() {
			t.Run(command+"/"+frame.name, func(t *testing.T) {
				cell, in, stdout := matrixRun(t, command, want.root, frame.frame)
				if cell != want.cells[i] || stdout != "" {
					t.Errorf("got %+v and stdout %q, want %+v and no stdout", cell, stdout, want.cells[i])
				}
				if in.deadlines != want.deadlines {
					t.Errorf("read deadlines = %d, want %d", in.deadlines, want.deadlines)
				}
				consumed := 0
				if want.reads {
					consumed = len(frame.frame) + 1
				}
				if in.consumed != consumed {
					t.Errorf("stdin consumed = %d bytes, want %d", in.consumed, consumed)
				}
			})
		}
	}
	if _, err := os.Stat(matrixRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s appeared: %v", matrixRoot, err)
	}
}

func TestApplicationRunLeavesOnlyDiscoveryAndObservationIndistinguishableWithoutAFixture(t *testing.T) {
	if _, err := os.Stat(matrixRoot); !errors.Is(err, os.ErrNotExist) {
		t.Skip(matrixRoot + " exists; the matrix needs it absent")
	}
	signature := map[string]string{}
	for command, want := range matrixWant {
		var parts []string
		for _, frame := range matrixFrames() {
			cell, in, stdout := matrixRun(t, command, want.root, frame.frame)
			parts = append(parts, fmt.Sprintf("%s|%d|%q|%q|%d|%d", frame.name, cell.code, cell.diagnostics, stdout, in.deadlines, in.consumed))
		}
		signature[command] = strings.Join(parts, ";")
	}
	groups := map[string][]string{}
	for command, s := range signature {
		groups[s] = append(groups[s], command)
	}
	for _, names := range groups {
		slices.Sort(names)
		if len(names) > 1 && !slices.Equal(names, []string{"discover-preserved-profile", "observe-preserved-profile"}) {
			t.Errorf("commands %q answer every frame identically", names)
		}
	}
	if signature["discover-preserved-profile"] != signature["observe-preserved-profile"] {
		t.Error("discovery and observation now differ without a fixture; the native test no longer has to be the only witness")
	}
}

func TestApplicationRunKeepsThePreparedInspectionToTheDevNamespace(t *testing.T) {
	if _, err := os.Stat(matrixRoot); !errors.Is(err, os.ErrNotExist) {
		t.Skip(matrixRoot + " exists; the matrix needs it absent")
	}
	prepared := matrixFrames()[3].frame
	// The Dev root reaches the read and its own refusal; the installed root is
	// refused before the read, so nothing is consumed.
	cell, in, _ := matrixRun(t, "inspect-prepared-empty-recovery", applicationDevRoot, prepared)
	if cell != (matrixCell{1, matrixPrepared}) || in.consumed != len(prepared)+1 {
		t.Errorf("Dev root = %+v, consumed %d", cell, in.consumed)
	}
	cell, in, _ = matrixRun(t, "inspect-prepared-empty-recovery", applicationInstalledRoot, prepared)
	if cell != matrixForeign || in.consumed != 0 {
		t.Errorf("installed root = %+v, consumed %d; want %+v and none", cell, in.consumed, matrixForeign)
	}
}

// Both closed helpers reject extra arguments before touching a request or descriptors.
func TestClosedReleaseHelpersRejectExtraArgumentsBeforeRequest(t *testing.T) {
	for _, name := range []string{closedReleaseHelperCommand, ownedReleaseHelperCommand} {
		t.Run(name, func(t *testing.T) {
			in := &matrixInput{reader: bytes.NewReader([]byte("request\n"))}
			out := &matrixOutput{}
			var diagnostics bytes.Buffer
			code := boot.Run([]string{name, "unexpected"}, in, out, &diagnostics)
			if code != 2 || diagnostics.String() != "usage: farol "+name+"\n" || out.Len() != 0 || in.consumed != 0 || in.deadlines != 0 {
				t.Fatalf("code=%d diagnostics=%q stdout=%q consumed=%d deadlines=%d", code, diagnostics.String(), out.String(), in.consumed, in.deadlines)
			}
		})
	}
}
