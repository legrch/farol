package fence

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestFilterUsesTheRunningMachinesNumbers(t *testing.T) {
	m, ok := machineFor(runtime.GOARCH)
	if !ok {
		t.Skip("NOT RUN: no filter for", runtime.GOARCH)
	}
	for name, want := range map[string]uint32{
		"socket":    unix.SYS_SOCKET,
		"connect":   unix.SYS_CONNECT,
		"clone":     unix.SYS_CLONE,
		"ioctl":     unix.SYS_IOCTL,
		"fchmodat":  unix.SYS_FCHMODAT,
		"fchmodat2": unix.SYS_FCHMODAT2,
		"utimensat": unix.SYS_UTIMENSAT,
		"ptrace":    unix.SYS_PTRACE,
		"seccomp":   unix.SYS_SECCOMP,
		"kill":      unix.SYS_KILL,
	} {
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
		"socketpair 1":     true,
		"socketpair 5":     true,
		"socketpair 2":     false,
		"kill " + engine:   false,
		"ring x":           false,
		"unshare x":        false,
		"ptrace " + engine: false,
		"watch " + f.other: false,
		"attribute " + filepath.Join(f.other, "secret"): false,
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

// Neither signals nor Landlock's scope of them are asked when a descriptor
// signals its owner, so these run with the rules of the oldest kernel.
func TestNoSignalLeavesThroughADescriptor(t *testing.T) {
	f := fenced(t).withProbe(t)
	for name, request := range map[string]string{
		"FIOSETOWN": "0x8901",
		"SIOCSPGRP": "0x8902",
	} {
		ended := func(without ...string) (syscall.Signal, string) {
			helper := exec.Command("/bin/sleep", "60")
			if err := helper.Start(); err != nil {
				t.Fatal(err)
			}
			result, stdout, _ := f.run(t, "./probe sigio "+request+" "+strconv.Itoa(helper.Process.Pid), without...)
			complete(t, result)
			_ = helper.Process.Kill()
			var status *exec.ExitError
			if err := helper.Wait(); !errors.As(err, &status) {
				t.Fatal(err)
			}
			return status.Sys().(syscall.WaitStatus).Signal(), stdout
		}
		for _, rules := range [][]string{{minimum}, nil} {
			if signal, stdout := ended(rules...); signal != unix.SIGKILL || stdout != "inappropriate ioctl for device\n" {
				t.Errorf("%s %v: a process outside got %v; %q", name, rules, signal, stdout)
			}
		}
		if signal, stdout := ended(minimum, noFilter); signal != unix.SIGIO || stdout != "allowed\n" {
			t.Errorf("%s: the test would not notice: %v %q", name, signal, stdout)
		}
	}
}

func TestAFileOpenForReadingIsNotChanged(t *testing.T) {
	f := fenced(t).withProbe(t)
	f.plan.Roots = append(f.plan.Roots, identified(t, f.other, Read))
	// The kernel looks at the descriptor first, the filter at the request.
	for name, request := range map[string]string{
		"verity":         "0x40806685",
		"btrfs snapshot": "0x50009417",
		"btrfs create":   "0x5000940e",
	} {
		if result, stdout, _ := f.run(t, "./probe ioctl -1 "+request, minimum); code(result) != 1 || stdout != "inappropriate ioctl for device\n" {
			t.Errorf("%s: %q", name, stdout)
		}
		if result, stdout, _ := f.run(t, "./probe ioctl -1 "+request, minimum, noFilter); code(result) != 1 || stdout != "bad file descriptor\n" {
			t.Errorf("%s: the test would not notice: %q", name, stdout)
		}
	}
	secret := filepath.Join(f.other, "secret")
	if _, stdout, _ := f.run(t, "./probe verity "+secret, minimum); stdout != "inappropriate ioctl for device\n" {
		t.Errorf("%q", stdout)
	}
	if _, stdout, _ := f.run(t, "./probe verity "+secret, minimum, noFilter); stdout == "inappropriate ioctl for device\n" {
		t.Log("NOT RUN on a file: this filesystem has no verity")
	}
}

func TestAttributesOutsideAreNotRead(t *testing.T) {
	f := fenced(t).withProbe(t)
	secret := filepath.Join(f.other, "secret")
	if err := unix.Setxattr(secret, "user.farol", []byte("outside"), 0); err != nil {
		t.Skip("NOT RUN: this filesystem keeps no attributes:", err)
	}
	for _, call := range []string{"read-attribute ", "list-attributes "} {
		if result, stdout, _ := f.run(t, "./probe "+call+secret, minimum); code(result) != 1 || stdout != "operation not supported\n" {
			t.Errorf("%s: %q", call, stdout)
		}
		if result, stdout, _ := f.run(t, "./probe "+call+secret, minimum, noFilter); code(result) != 0 || stdout != "allowed\n" {
			t.Errorf("%s: the test would not notice: %q", call, stdout)
		}
	}
}
