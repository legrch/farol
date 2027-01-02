package fence

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// landlockVersion is what the running kernel enforces, 0 for none.
func landlockVersion() int {
	version, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		return 0
	}
	return int(version)
}

func createRuleset(r ruleset) (int, error) {
	attributes := unix.LandlockRulesetAttr{
		Handled_access_fs:  r.files,
		Handled_access_net: r.network,
		Scoped:             r.scoped,
	}
	// The fields after Scoped are of later kernels and are never set here.
	size := unsafe.Offsetof(attributes.Quiet_access_fs)
	if r.scoped == 0 {
		// A kernel before version 6 does not know Scoped.
		size = unsafe.Offsetof(attributes.Scoped)
	}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attributes)), size, 0)
	if errno != 0 {
		return -1, errno
	}
	return int(fd), nil
}

// allow adds rights below the object target already refers to.
func allow(rules, target int, rights uint64) error {
	// struct landlock_path_beneath_attr is packed: 64 bits, then a descriptor.
	var attributes [12]byte
	*(*uint64)(unsafe.Pointer(&attributes[0])) = rights
	*(*int32)(unsafe.Pointer(&attributes[8])) = int32(target)
	_, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(rules), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&attributes[0])), 0, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

// restrict puts the ruleset on this thread and all it starts.
func restrict(rules int) error {
	_, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(rules), 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
