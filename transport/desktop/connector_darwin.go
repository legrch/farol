//go:build darwin

package desktop

import "golang.org/x/sys/unix"

// connectorParent holds every connector's private root.
const connectorParent = "/private/tmp"

// macOS protects /private/tmp itself; the connector qualifies its own root below.
func qualifiedConnectorParent() bool { return true }

func systemPeer(fd int) (uint32, bool) { return peerUser(fd, unix.GetsockoptXucred) }

// peerUser names the user at the other end of fd. A failed read or an unknown
// credential layout names none.
func peerUser(fd int, read func(fd, level, opt int) (*unix.Xucred, error)) (uint32, bool) {
	credential, err := read(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil || credential == nil || credential.Version != 0 {
		return 0, false
	}
	return credential.Uid, true
}
