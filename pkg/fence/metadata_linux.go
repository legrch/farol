package fence

import (
	"bytes"
	"encoding/binary"
	"os"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// notice is struct seccomp_notif and answered is struct seccomp_notif_resp.
type notice struct {
	ID           uint64
	Process      uint32
	Flags        uint32
	Call         int32
	Architecture uint32
	Pointer      uint64
	Arguments    [6]uint64
}

type answered struct {
	ID    uint64
	Value int64
	Error int32
	Flags uint32
}

// broker carries out the metadata changes the filter hands over. The call of
// the command itself never runs: the broker resolves the object once, proves
// that it lies below a writable tree and changes that object.
type broker struct {
	listener int
	calls    map[uint32]string
	trees    []openedTree
}

type openedTree struct {
	path string
	fd   int
}

func newBroker(plan Plan, listener int) (*broker, error) {
	b := &broker{
		listener: listener,
		calls:    map[uint32]string{},
	}
	m, ok := machineFor(runtime.GOARCH)
	if !ok {
		return nil, refuse(Confined)
	}
	for _, name := range notified {
		if number, ok := m.calls[name]; ok {
			b.calls[number] = name
		}
	}
	for _, tree := range plan.writable() {
		fd, err := openTree(tree)
		if err != nil {
			return nil, refuse(Directory)
		}
		b.trees = append(b.trees, openedTree{tree.Path, fd})
	}
	return b, nil
}

// serve ends when no process holds the filter any more.
func (b *broker) serve() {
	for {
		ready := []unix.PollFd{{
			Fd:     int32(b.listener),
			Events: unix.POLLIN,
		}}
		if _, err := unix.Poll(ready, -1); err != nil && err != unix.EINTR {
			return
		}
		if ready[0].Revents&unix.POLLIN == 0 {
			if ready[0].Revents != 0 {
				return
			}
			continue
		}
		var n notice
		if errno := b.control(unix.SECCOMP_IOCTL_NOTIF_RECV, unsafe.Pointer(&n)); errno != 0 {
			continue // The caller died, or a signal interrupted the wait.
		}
		reply := answered{
			ID:    n.ID,
			Error: -int32(b.answer(n)),
		}
		_ = b.control(unix.SECCOMP_IOCTL_NOTIF_SEND, unsafe.Pointer(&reply))
	}
}

func (b *broker) control(request uintptr, argument unsafe.Pointer) unix.Errno {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(b.listener), request, uintptr(argument))
	return errno
}

func (b *broker) answer(n notice) unix.Errno {
	c, ok := changeOf(b.calls[uint32(n.Call)], n.Arguments)
	if !ok {
		return unix.EINVAL
	}
	target, times, errno := b.resolve(n, c)
	if errno != 0 {
		return errno
	}
	defer unix.Close(target)
	var err error
	switch c.kind {
	case changeMode:
		err = changeModeOf(target, c.mode)
	case changeOwner:
		err = unix.Fchownat(target, "", c.uid, c.gid, unix.AT_EMPTY_PATH)
	case changeTimes:
		err = unix.UtimesNanoAt(target, "", times, unix.AT_EMPTY_PATH)
	}
	if err == nil {
		return 0
	}
	if errno, ok := err.(unix.Errno); ok {
		return errno
	}
	return unix.EPERM
}

func changeModeOf(fd int, mode uint32) error {
	var empty [1]byte
	if _, _, errno := unix.Syscall6(unix.SYS_FCHMODAT2, uintptr(fd), uintptr(unsafe.Pointer(&empty[0])), uintptr(mode&0o7777), unix.AT_EMPTY_PATH, 0, 0); errno != 0 {
		return errno
	}
	return nil
}

// resolve finds the object as the caller names it, then opens the same object
// again from a writable tree without leaving it.
func (b *broker) resolve(n notice, c change) (int, []unix.Timespec, unix.Errno) {
	caller := "/proc/" + strconv.FormatUint(uint64(n.Process), 10)
	name, times, errno := b.read(caller, c)
	if errno != 0 {
		return -1, nil, errno
	}
	start := caller + "/cwd"
	if c.directory != currentDirectory {
		start = caller + "/fd/" + strconv.Itoa(c.directory)
	}
	from, err := unix.Open(start, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		if c.directory != currentDirectory && err == unix.ENOENT {
			return -1, nil, unix.EBADF
		}
		return -1, nil, unix.EPERM
	}
	defer unix.Close(from)
	object := from
	if name != "" {
		flags := uint64(unix.O_PATH | unix.O_CLOEXEC)
		if !c.follow {
			flags |= unix.O_NOFOLLOW
		}
		object, err = unix.Openat2(from, name, &unix.OpenHow{
			Flags:   flags,
			Resolve: unix.RESOLVE_NO_MAGICLINKS,
		})
		if err != nil {
			if errno, ok := err.(unix.Errno); ok {
				return -1, nil, errno
			}
			return -1, nil, unix.EPERM
		}
		defer unix.Close(object)
	}
	// The process still waits in the call, so its number, memory and
	// descriptors read above were its own.
	if b.control(unix.SECCOMP_IOCTL_NOTIF_ID_VALID, unsafe.Pointer(&n.ID)) != 0 {
		return -1, nil, unix.ESRCH
	}
	target, ok := b.below(object)
	if !ok {
		return -1, nil, unix.EPERM
	}
	return target, times, 0
}

// below reopens object inside a writable tree. The name is only a hint: the
// kernel keeps the walk below the tree, and the object has to be the same.
func (b *broker) below(object int) (int, bool) {
	var want, got unix.Stat_t
	path, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(object))
	if err != nil || unix.Fstat(object, &want) != nil {
		return -1, false
	}
	for _, tree := range b.trees {
		if !within(tree.path, path) {
			continue
		}
		relative := strings.TrimPrefix(strings.TrimPrefix(path, tree.path), "/")
		if relative == "" {
			relative = "."
		}
		fd, err := unix.Openat2(tree.fd, relative, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC | unix.O_NOFOLLOW,
			Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
		if err != nil {
			continue
		}
		if unix.Fstat(fd, &got) == nil && got.Dev == want.Dev && got.Ino == want.Ino {
			return fd, true
		}
		unix.Close(fd)
	}
	return -1, false
}

// read copies the name and the times out of the calling process.
func (b *broker) read(caller string, c change) (string, []unix.Timespec, unix.Errno) {
	now := []unix.Timespec{{Nsec: unix.UTIME_NOW}, {Nsec: unix.UTIME_NOW}}
	if c.name == 0 && c.times == 0 {
		return "", now, 0
	}
	memory, err := unix.Open(caller+"/mem", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", nil, unix.EPERM
	}
	defer unix.Close(memory)
	name := ""
	if c.name != 0 {
		var errno unix.Errno
		if name, errno = text(memory, c.name); errno != 0 {
			return "", nil, errno
		}
		if name == "" && !c.self {
			return "", nil, unix.ENOENT
		}
	}
	if c.times == 0 {
		return name, now, 0
	}
	raw := make([]byte, map[timeUnit]int{
		nanoseconds:  32,
		microseconds: 32,
		seconds:      16,
	}[c.unit])
	if n, err := unix.Pread(memory, raw, int64(c.times)); err != nil || n != len(raw) {
		return "", nil, unix.EFAULT
	}
	word := func(index int) int64 { return int64(binary.LittleEndian.Uint64(raw[8*index:])) }
	var times []unix.Timespec
	for index := range 2 {
		switch c.unit {
		case seconds:
			times = append(times, unix.Timespec{Sec: word(index)})
		case microseconds:
			if word(2*index+1) < 0 || word(2*index+1) >= 1e6 {
				return "", nil, unix.EINVAL
			}
			times = append(times, unix.Timespec{
				Sec:  word(2 * index),
				Nsec: word(2*index+1) * 1000,
			})
		default:
			times = append(times, unix.Timespec{
				Sec:  word(2 * index),
				Nsec: word(2*index + 1),
			})
		}
	}
	return name, times, 0
}

// text reads a name of the calling process, page by page, because the page
// after the name may not exist.
func text(memory int, address uint64) (string, unix.Errno) {
	const page = 4096
	var out []byte
	for len(out) <= unix.PathMax {
		data := make([]byte, page-address%page)
		n, err := unix.Pread(memory, data, int64(address))
		if err != nil || n <= 0 {
			return "", unix.EFAULT
		}
		if end := bytes.IndexByte(data[:n], 0); end >= 0 {
			out = append(out, data[:end]...)
			if len(out) >= unix.PathMax {
				return "", unix.ENAMETOOLONG
			}
			return string(out), 0
		}
		out, address = append(out, data[:n]...), address+uint64(n)
	}
	return "", unix.ENAMETOOLONG
}
