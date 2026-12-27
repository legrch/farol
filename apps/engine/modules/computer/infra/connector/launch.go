//go:build darwin || linux

package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/limit"
)

const (
	launchName   = "computer-go-launch.json"
	socketName   = "computer.sock"
	launchSchema = "farol-go-connector/1"
	launchBytes  = 16384
)

var (
	rootName   = regexp.MustCompile(`^farol-mcp-[A-Za-z0-9-]+$`)
	hexDigest  = regexp.MustCompile(`^[a-f0-9]{64}$`)
	launchKeys = []string{"schema", "opened", "lifecycleRoot", "challengeSha256"}
)

// Load reads the launch file the engine published beside its socket. The file
// selects transport resources only; the engine rechecks every operation. Every
// refusal is the same one, which quotes nothing of the file.
func (Entry) Load(file string) (client.MemberLaunch, error) {
	launch, ok := load(file, uint32(os.Getuid()))
	if !ok {
		return client.MemberLaunch{}, failure.New(failure.Refused, codeLaunch)
	}
	return launch, nil
}

func load(file string, user uint32) (client.MemberLaunch, bool) {
	none := client.MemberLaunch{}
	if !canonical(file) || filepath.Base(file) != launchName || !qualifiedParent() {
		return none, false
	}
	root := filepath.Dir(file)
	beforeRoot, ok := privateRoot(root, user)
	if !ok {
		return none, false
	}
	var before, held, after, entry unix.Stat_t
	if unix.Lstat(file, &before) != nil || !privateFile(&before, user) {
		return none, false
	}
	fd, err := unix.Open(file, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return none, false
	}
	opened := os.NewFile(uintptr(fd), launchName)
	defer opened.Close()
	if unix.Fstat(fd, &held) != nil || !privateFile(&held, user) || !unchanged(&before, &held) {
		return none, false
	}
	// One byte over the bound shows a file that grew.
	data, err := limit.Read(io.LimitReader(opened, launchBytes+1), launchBytes+1)
	if err != nil || int64(len(data)) != int64(before.Size) || unix.Fstat(fd, &after) != nil || !unchanged(&before, &after) ||
		unix.Lstat(file, &entry) != nil || !unchanged(&before, &entry) {
		return none, false
	}
	if afterRoot, ok := privateRoot(root, user); !ok || afterRoot.Dev != beforeRoot.Dev || afterRoot.Ino != beforeRoot.Ino {
		return none, false
	}
	launch, ok := parse(data)
	if !ok || filepath.Dir(launch.Opened.Endpoint.SocketPath) != root {
		return none, false
	}
	digest := sha256.Sum256(data)
	launch.SHA256 = hex.EncodeToString(digest[:])
	return launch, true
}

// parse admits the closed shape of a launch file: exactly these four fields,
// no key twice, and an endpoint of a root the engine makes.
func parse(data []byte) (client.MemberLaunch, bool) {
	none := client.MemberLaunch{}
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
	var schema, lifecycle, challenge string
	var opened wire.ComputerConnectorOpened
	if json.Unmarshal(fields["schema"], &schema) != nil || schema != launchSchema ||
		json.Unmarshal(fields["lifecycleRoot"], &lifecycle) != nil || !canonical(lifecycle) ||
		json.Unmarshal(fields["challengeSha256"], &challenge) != nil || !hexDigest.MatchString(challenge) ||
		wire.Validate("ComputerConnectorOpened", fields["opened"]) != nil || json.Unmarshal(fields["opened"], &opened) != nil {
		return none, false
	}
	socket := opened.Endpoint.SocketPath
	if !canonical(socket) || filepath.Base(socket) != socketName || filepath.Dir(filepath.Dir(socket)) != connectorParent ||
		!rootName.MatchString(filepath.Base(filepath.Dir(socket))) {
		return none, false
	}
	return client.MemberLaunch{Opened: openedFromWire(opened), LifecycleRoot: lifecycle, ChallengeSHA256: challenge}, true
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
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}
