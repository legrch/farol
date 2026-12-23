package fence

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestFilterUsesTheRunningMachinesNumbers(t *testing.T) {
	m, ok := machineFor(runtime.GOARCH)
	if !ok {
		t.Skip("NOT RUN: no filter for", runtime.GOARCH)
	}
	for name, want := range map[string]uint32{"socket": unix.SYS_SOCKET, "connect": unix.SYS_CONNECT, "clone": unix.SYS_CLONE, "ioctl": unix.SYS_IOCTL,
		"fchmodat": unix.SYS_FCHMODAT, "fchmodat2": unix.SYS_FCHMODAT2, "utimensat": unix.SYS_UTIMENSAT, "ptrace": unix.SYS_PTRACE, "seccomp": unix.SYS_SECCOMP, "kill": unix.SYS_KILL} {
		if m.calls[name] != want {
			t.Error(name, m.calls[name], want)
		}
	}
	if newListener != unix.SECCOMP_FILTER_FLAG_NEW_LISTENER {
		t.Error("listener flag")
	}
	if _, err := install(nil); err == nil {
		t.Error("an empty filter was installed")
	}
}

func TestThereIsNoNetwork(t *testing.T) {
	f := fenced(t).withProbe(t)
	stream, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	datagram, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer datagram.Close()
	port := func(a net.Addr) string { return a.String()[strings.LastIndexByte(a.String(), ':')+1:] }
	tcp := "exec 3<>/dev/tcp/127.0.0.1/" + port(stream.Addr())
	udp := "echo leaked > /dev/udp/127.0.0.1/" + port(datagram.LocalAddr())
	arrived := func() bool {
		_ = datagram.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		_, _, err := datagram.ReadFrom(make([]byte, 100))
		return err == nil
	}
	if result, _, _ := f.run(t, tcp); code(result) == 0 {
		t.Error("a TCP connection")
	}
	// Landlock alone still refuses TCP; both rules have to go.
	if result, _, _ := f.run(t, tcp, noFilter); code(result) == 0 {
		t.Error("a TCP connection without the filter")
	}
	if result, _, stderr := f.run(t, tcp, noFilter, noFiles); code(result) != 0 {
		t.Error("the test would not notice TCP", stderr)
	}
	if result, _, _ := f.run(t, udp); code(result) == 0 || arrived() {
		t.Error("a datagram")
	}
	if result, _, stderr := f.run(t, udp, noFilter); code(result) != 0 || !arrived() {
		t.Error("the test would not notice UDP", stderr)
	}
	for _, family := range []int{unix.AF_UNIX, unix.AF_INET, unix.AF_INET6, unix.AF_NETLINK, unix.AF_PACKET, unix.AF_VSOCK} {
		if result, stdout, _ := f.run(t, "./probe socket "+strconv.Itoa(family)+" 2"); code(result) != 1 || stdout != "operation not permitted\n" {
			t.Error("family", family, code(result), stdout)
		}
	}
	if result, stdout, _ := f.run(t, "./probe socket 1 1", noFilter); code(result) != 0 {
		t.Error("the test would not notice a socket", stdout)
	}
}

func TestTheFilterClosesWhatLandlockLeavesOpen(t *testing.T) {
	f := fenced(t).withProbe(t)
	engine := strconv.Itoa(os.Getpid())
	for call, allowed := range map[string]bool{
		"socketpair 1": true, "socketpair 5": true, "socketpair 2": false, "kill " + engine: false, "ring x": false, "unshare x": false,
		"ptrace " + engine: false, "watch " + f.other: false, "attribute " + filepath.Join(f.other, "secret"): false,
	} {
		result, stdout, stderr := f.run(t, "./probe "+call)
		complete(t, result)
		if (code(result) == 0) != allowed || stdout == "" {
			t.Error(call, code(result), stdout, stderr)
		}
	}
	for _, call := range []string{"socketpair 2", "watch " + f.other} {
		if result, stdout, _ := f.run(t, "./probe "+call, noFilter); code(result) != 0 {
			t.Error("the test would not notice", call, stdout)
		}
	}
	if result, stdout, _ := f.run(t, "./probe kill "+engine, noFilter, noFiles); code(result) != 0 {
		t.Error("the test would not notice a signal", stdout)
	}
	r, err := rulesetFor(landlockVersion())
	if err != nil {
		t.Fatal(err)
	}
	// Its own processes stay the command's to signal where the kernel scopes it.
	result, _, stderr := f.run(t, "sleep 3 & kill $!; wait $!")
	complete(t, result)
	if r.signals != (code(result) == 128+int(unix.SIGTERM)) {
		t.Error(r.signals, code(result), stderr)
	}
}

// The oldest accepted kernel cannot confine signals, so there the filter denies
// them all. A newer kernel enforces that older set of rules just as well.
func TestTheMinimumKernelsRulesDenyEverySignal(t *testing.T) {
	f := fenced(t)
	script := "echo work > made; cat made; kill -0 " + strconv.Itoa(os.Getpid()) + " && echo engine; sleep 1 & kill $! && echo own; wait; cat ../other/secret; exit 0"
	result, stdout, stderr := f.run(t, script, minimum)
	complete(t, result)
	if code(result) != 0 || stdout != "work\n" {
		t.Fatalf("%d %q %q", code(result), stdout, stderr)
	}
	if result, stdout, stderr = f.run(t, script, minimum, noFilter); code(result) != 0 || stdout != "work\nengine\nown\n" {
		t.Fatalf("the test would not notice: %d %q %q", code(result), stdout, stderr)
	}
}
