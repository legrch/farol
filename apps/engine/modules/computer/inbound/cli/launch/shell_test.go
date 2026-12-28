package launch

import (
	"errors"
	"syscall"
	"testing"
	"time"

	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
)

// filled is the raw read end of a closed pipe holding data, owned by whoever
// reads or closes it next.
func filled(t *testing.T, data string) int {
	t.Helper()
	var ends [2]int
	if err := syscall.Pipe(ends[:]); err != nil {
		t.Fatal(err)
	}
	n, err := syscall.Write(ends[1], []byte(data))
	if closed := syscall.Close(ends[1]); err != nil || closed != nil || n != len(data) {
		t.Fatal(n, err, closed)
	}
	return ends[0]
}

func TestServeReadsTheShellSelectionOnce(t *testing.T) {
	s := &spy{shell: &shellSelection{"decoded"}}
	descriptor := filled(t, "12345678") // The bound is inclusive.
	code, diagnostics := run(s, descriptor, arguments(t, "--shell-support-fd=3", "--owner=o", "--host-lifetime=h", "--child-launch=k")...)
	if code != 0 || diagnostics != "" || s.serves != 1 || string(s.raw) != "12345678" || s.launch.Shell != s.shell {
		t.Fatalf("%d %q %+v", code, diagnostics, s)
	}
	// The decoder sees the parsed launch without a Shell selection of its own.
	if s.decoded.Shell != nil || s.decoded.OwnerID != "o" || s.decoded.Profile.Device == 0 {
		t.Fatalf("decoded against %+v", s.decoded)
	}
	// The descriptor was consumed and released: there is no second attempt.
	if _, err := syscall.Read(descriptor, make([]byte, 1)); err != syscall.EBADF {
		t.Fatal("descriptor retained", err)
	}
}

// The launcher relies on this bound; a stalled descriptor must not hold startup.
func TestShellDeadlineIsTwoSeconds(t *testing.T) {
	if shellDeadline != 2*time.Second {
		t.Fatal(shellDeadline)
	}
}

// Every refusal is the same settled process failure.
func TestShellRefusalIsExact(t *testing.T) {
	const line = "SHELL_LAUNCH_METADATA_INVALID\n"
	want := processct.Failure{Code: "SHELL_LAUNCH_METADATA_INVALID", Outcome: "refused", Retry: "never"}
	for name, c := range map[string]struct {
		data      string
		decodeErr error
		decoded   bool
	}{
		"oversize": {data: "123456789"},
		"empty":    {},
		"decoder":  {data: "1", decodeErr: errors.New("shell: launch metadata refused"), decoded: true},
	} {
		s := &spy{shellErr: c.decodeErr}
		lifetime := []string{"--shell-support-fd=3", "--host-lifetime=h", "--child-launch=k"}
		code, diagnostics := run(s, filled(t, c.data), arguments(t, lifetime...)...)
		if code != 2 || diagnostics != line || s.serves != 0 || (s.decoded != nil) != c.decoded {
			t.Error(name, code, diagnostics)
		}
		selection, err := decodeShell(s.dependencies(), []byte(c.data), checkedLaunch())
		var failure *processct.Failure
		if c.decoded && (selection != nil || !errors.As(err, &failure) || *failure != want) {
			t.Error(name, selection, err)
		}
	}
}

// A profile without mutation storage, or a launch that names no host, has no
// Shell: the payload is read, so that its writer ends, and dropped.
func TestShellPayloadIsDroppedWithoutMutationStorage(t *testing.T) {
	s := &spy{shell: &shellSelection{"decoded"}}
	descriptor := filled(t, "1")
	code, diagnostics := run(s, descriptor, arguments(t, "--shell-support-fd=3")...)
	if code != 0 || diagnostics != "" || s.serves != 1 || s.decoded != nil || s.launch.Shell != nil {
		t.Fatalf("%d %q %+v", code, diagnostics, s)
	}
	if _, err := syscall.Read(descriptor, make([]byte, 1)); err != syscall.EBADF {
		t.Fatal("descriptor retained", err)
	}
}

// Every descriptor this process opens is close-on-exec, so one that carries the
// flag was not inherited from the launcher: it is refused unread and left open.
func TestShellRefusesADescriptorThatWasNotInherited(t *testing.T) {
	descriptor := filled(t, "1")
	syscall.CloseOnExec(descriptor)
	defer syscall.Close(descriptor)
	s := &spy{shell: &shellSelection{"decoded"}}
	code, diagnostics := run(s, descriptor, arguments(t, "--shell-support-fd=3")...)
	if code != 2 || diagnostics != "SHELL_LAUNCH_METADATA_INVALID\n" || s.serves != 0 || s.decoded != nil {
		t.Fatalf("%d %q %+v", code, diagnostics, s)
	}
	if n, err := syscall.Read(descriptor, make([]byte, 2)); n != 1 || err != nil {
		t.Fatal("the process's own descriptor was read or closed", n, err)
	}
}
