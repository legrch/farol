//go:build darwin || linux

package connector

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/limit"
)

const (
	launchName  = "computer-go-launch.json"
	socketName  = "computer.sock"
	launchBytes = 16384
)

var (
	rootName   = regexp.MustCompile(`^farol-mcp-[A-Za-z0-9-]+$`)
	launchKeys = []string{"schema", "opened", "lifecycleRoot"}
)

// Load reads the launch file the engine published beside its socket. The file
// selects transport resources only; the engine rechecks every operation. Every
// refusal is the same one, which quotes nothing of the file.
func (Entry) Load(file string) (clientport.MemberLaunch, error) {
	launch, ok := load(file, uint32(os.Getuid()))
	if !ok {
		return clientport.MemberLaunch{}, failure.New(failure.Refused, codeLaunch)
	}
	return launch, nil
}

// load reads in steps, so that each recheck answers for what may have changed
// since the step before it.
func load(file string, user uint32) (clientport.MemberLaunch, bool) {
	none := clientport.MemberLaunch{}
	held, ok := openLaunch(file, user)
	if !ok {
		return none, false
	}
	defer held.close()
	data, ok := held.read()
	if !ok {
		return none, false
	}
	return held.admit(data)
}

// heldLaunch is a launch file held open, with what was seen of it and of its
// root before anything was read.
type heldLaunch struct {
	name string
	root string
	user uint32
	// The number is kept: File.Fd may change the descriptor's blocking mode.
	fd         int
	file       *os.File
	before     unix.Stat_t
	beforeRoot unix.Stat_t
}

// openLaunch checks the root and the file and holds the file open. A refused
// file is left closed.
func openLaunch(file string, user uint32) (*heldLaunch, bool) {
	if !canonical(file) || filepath.Base(file) != launchName || !qualifiedParent() {
		return nil, false
	}
	root := filepath.Dir(file)
	beforeRoot, ok := privateRoot(root, user)
	if !ok {
		return nil, false
	}
	var before, held unix.Stat_t
	if unix.Lstat(file, &before) != nil || !privateFile(&before, user) {
		return nil, false
	}
	fd, err := unix.Open(file, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	opened := os.NewFile(uintptr(fd), launchName)
	if unix.Fstat(fd, &held) != nil || !privateFile(&held, user) || !unchanged(&before, &held) {
		opened.Close()
		return nil, false
	}
	return &heldLaunch{
		name:       file,
		root:       root,
		user:       user,
		fd:         fd,
		file:       opened,
		before:     before,
		beforeRoot: beforeRoot,
	}, true
}

// read returns the bytes of a file that stayed, while they were read, the one
// that was opened and the one under its name.
func (h *heldLaunch) read() ([]byte, bool) {
	var after, entry unix.Stat_t
	// One byte over the bound shows a file that grew.
	data, err := limit.Read(io.LimitReader(h.file, launchBytes+1), launchBytes+1)
	if err != nil || int64(len(data)) != int64(h.before.Size) || unix.Fstat(h.fd, &after) != nil || !unchanged(&h.before, &after) ||
		unix.Lstat(h.name, &entry) != nil || !unchanged(&h.before, &entry) {
		return nil, false
	}
	return data, true
}

// admit looks at the root for the last time and gives what the bytes say.
func (h *heldLaunch) admit(data []byte) (clientport.MemberLaunch, bool) {
	none := clientport.MemberLaunch{}
	if afterRoot, ok := privateRoot(h.root, h.user); !ok || !descriptor.Same(afterRoot, h.beforeRoot) {
		return none, false
	}
	launch, ok := parse(data)
	if !ok || filepath.Dir(launch.Opened.Endpoint.SocketPath) != h.root {
		return none, false
	}
	launch.SHA256 = digest.Of(data)
	return launch, true
}

func (h *heldLaunch) close() {
	h.file.Close()
}

// parse admits the closed shape of a launch file: exactly these three fields,
// no key twice, and an endpoint of a root the engine makes.
func parse(data []byte) (clientport.MemberLaunch, bool) {
	none := clientport.MemberLaunch{}
	if len(data) == 0 || len(data) > launchBytes || ipc.ValidateJSON(data) != nil {
		return none, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || len(fields) != len(launchKeys) {
		return none, false
	}
	for _, key := range launchKeys {
		if _, ok := fields[key]; !ok {
			return none, false
		}
	}
	var schema, lifecycle string
	var opened wire.ComputerConnectorOpened
	if json.Unmarshal(fields["schema"], &schema) != nil || schema != launchSchema ||
		json.Unmarshal(fields["lifecycleRoot"], &lifecycle) != nil || !canonical(lifecycle) ||
		wire.Validate("ComputerConnectorOpened", fields["opened"]) != nil || json.Unmarshal(fields["opened"], &opened) != nil {
		return none, false
	}
	socket := opened.Endpoint.SocketPath
	if !canonical(socket) || filepath.Base(socket) != socketName || filepath.Dir(filepath.Dir(socket)) != connectorParent ||
		!rootName.MatchString(filepath.Base(filepath.Dir(socket))) {
		return none, false
	}
	return clientport.MemberLaunch{
		Opened:        openedFromWire(opened),
		LifecycleRoot: lifecycle,
	}, true
}

// canonical reports an absolute path already in its clean form.
func canonical(path string) bool {
	return len(path) > 1 && len(path) <= 4096 && !strings.ContainsRune(path, 0) && filepath.IsAbs(path) && filepath.Clean(path) == path
}

// privateRoot is a directory of this user alone, reached through no link.
func privateRoot(root string, user uint32) (unix.Stat_t, bool) {
	var stat unix.Stat_t
	if unix.Lstat(root, &stat) != nil || uint32(stat.Mode)&unix.S_IFMT != unix.S_IFDIR || stat.Uid != user || uint32(stat.Mode)&0o7777 != 0o700 {
		return stat, false
	}
	real, err := filepath.EvalSymlinks(root)
	return stat, err == nil && real == root
}

// privateFile is a regular file of this user alone, under one name, within the
// bound.
func privateFile(stat *unix.Stat_t, user uint32) bool {
	return uint32(stat.Mode)&unix.S_IFMT == unix.S_IFREG && uint64(stat.Nlink) == 1 && stat.Uid == user &&
		uint32(stat.Mode)&0o7777 == 0o600 && stat.Size > 0 && stat.Size <= launchBytes
}

func unchanged(a, b *unix.Stat_t) bool {
	return descriptor.Same(*a, *b) && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}
