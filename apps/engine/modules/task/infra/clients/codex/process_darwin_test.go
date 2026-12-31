package codex

import "testing"

// temporaryRoot is this system's physical shared temporary directory, short
// enough for a Unix socket path below it.
const temporaryRoot = "/private/tmp"

// proxyPath is written out so a changed childPath cannot change what is expected.
const proxyPath = "PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

func TestChildPathIsFixed(t *testing.T) {
	if "PATH="+childPath != proxyPath {
		t.Fatal("proxy PATH changed", childPath)
	}
}

func TestDaemonTemporaryIsTheSharedOne(t *testing.T) {
	if daemonTemporary != temporaryRoot {
		t.Fatal("another temporary folder", daemonTemporary)
	}
}
