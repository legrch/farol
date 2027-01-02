package fence

// The seccomp filter closes what Landlock leaves open: every socket, the calls
// that read or change a file's metadata by name, kernel objects shared by one
// user, and signals where the kernel cannot scope them. ioctl and fcntl carry
// many calls each, so for them it lists what is allowed. The table in
// docs/reference/modules/computer/infra/process.md gives the reason of each. It is computed here without any
// system interface so that every platform can test it.

// instruction is one classic BPF instruction, laid out as struct sock_filter.
type instruction struct {
	Code uint16
	Jt   uint8
	Jf   uint8
	K    uint32
}

const (
	bpfLoad   = 0x20 // A = the 32-bit word at offset K of seccomp_data
	bpfAnd    = 0x54
	bpfEqual  = 0x15
	bpfAtMost = 0x25 // jump if A > K
	bpfReturn = 0x06
)

const (
	actionAllow  = 0x7fff0000
	actionError  = 0x00050000
	actionNotify = 0x7fc00000
	actionKill   = 0x80000000
)

const (
	errorPermission  = 1
	errorInvalid     = 22
	errorNoTerminal  = 25
	errorNoCall      = 38
	errorUnsupported = 95
)

// Offsets in struct seccomp_data. Both architectures are little-endian, so the
// low word of an argument comes first.
const (
	dataCall         = 0
	dataArchitecture = 4
	dataArguments    = 16
)

// foreignCalls is the bit of the x32 entry of an x86-64 kernel.
const foreignCalls = 0x40000000

// lastCall is the newest system call this filter was written against. A later
// one answers "no such call", which every program has to expect anyway.
const lastCall = 467

// machine is one supported architecture and its numbers.
type machine struct {
	architecture uint32
	foreign      bool // it also has the x32 entry
	calls        map[string]uint32
}

func machineFor(architecture string) (machine, bool) {
	switch architecture {
	case "amd64":
		return machine{
			architecture: 0xc000003e,
			foreign:      true,
			calls:        callsAMD64,
		}, true
	case "arm64":
		return machine{
			architecture: 0xc00000b7,
			calls:        callsARM64,
		}, true
	}
	return machine{}, false
}

// denied answers "operation not permitted", as the macOS profile does. A
// Unix-domain socket is a network call there as well, so no family is left.
var denied = []string{
	"socket", "connect", "accept", "accept4", "bind", "listen",
	// Rings carry out calls that no filter sees.
	"io_uring_setup", "io_uring_enter", "io_uring_register",
	// Other processes and their descriptors.
	"ptrace", "process_vm_readv", "process_vm_writev", "pidfd_getfd", "perf_event_open", "bpf", "userfaultfd",
	"kcmp", "process_madvise", "process_mrelease",
	// Another view of the file tree, or a way around it.
	"mount", "umount2", "pivot_root", "chroot", "move_mount", "open_tree", "open_tree_attr", "fsopen", "fsconfig", "fsmount", "fspick",
	"mount_setattr", "unshare", "setns", "name_to_handle_at", "open_by_handle_at", "statmount", "listmount", "quotactl", "quotactl_fd",
	// Watching a directory tells its names without a right to read it.
	"fanotify_init", "fanotify_mark", "inotify_add_watch",
	// Objects every process of one user shares.
	"add_key", "request_key", "keyctl", "shmget", "shmat", "shmctl", "semget", "semop", "semctl", "semtimedop",
	"msgget", "msgsnd", "msgrcv", "msgctl", "mq_open", "mq_unlink", "syslog",
}

// unsupported answers as a filesystem without the feature does. Landlock has no
// right for attributes, so reading them by name would reach every file; the
// descriptor forms stay, because opening the file was checked.
var unsupported = []string{"setxattr", "lsetxattr", "fsetxattr", "removexattr", "lremovexattr", "fremovexattr", "setxattrat", "removexattrat",
	"getxattr", "lgetxattr", "listxattr", "llistxattr", "getxattrat", "listxattrat"}

// notified are the metadata changes. Landlock has no right for them, so the
// supervisor carries out each one itself, below a writable tree only.
var notified = []string{"chmod", "fchmod", "fchmodat", "fchmodat2", "chown", "lchown", "fchown", "fchownat", "utime", "utimes", "futimesat", "utimensat"}

// ownOnly are calls on a process and the leading arguments that name the caller
// itself. Any other value may be a process of the same user outside the tree.
var ownOnly = []struct {
	name string
	own  []uint32
}{
	{"prlimit64", []uint32{0}}, {"sched_setaffinity", []uint32{0}}, {"sched_setparam", []uint32{0}}, {"sched_setscheduler", []uint32{0}},
	{"sched_setattr", []uint32{0}}, {"setpriority", []uint32{0, 0}}, {"ioprio_set", []uint32{1, 0}},
	{"migrate_pages", []uint32{0}}, {"move_pages", []uint32{0}}, {"get_robust_list", []uint32{0}},
}

// signalling are the calls that reach another process where the kernel cannot
// confine signals to the tree.
var signalling = []string{"kill", "tkill", "tgkill", "rt_sigqueueinfo", "rt_tgsigqueueinfo", "pidfd_send_signal"}

// deviceControls are the ioctl requests that read, or that change nothing but
// the descriptor or its open file; the two clones write, and need the file open
// for writing. Any other one answers "not a terminal", as a file without the request does: among them are
// some that change a file through a descriptor open for reading, make another
// process the owner of a socket, or type into a terminal.
var deviceControls = []uint32{
	0x5450, 0x5451, 0x5421, 0x5452, 0x541b, // FIONCLEX, FIOCLEX, FIONBIO, FIOASYNC, FIONREAD
	0x5401, 0x802c542a, 0x5413, 0x540f, 0x5429, 0x5411, // TCGETS, TCGETS2, TIOCGWINSZ, TIOCGPGRP, TIOCGSID, TIOCOUTQ
	0x40049409, 0x4020940d, // FICLONE, FICLONERANGE
	0x80086601, 0x801c581f, 0xc020660b, // FS_IOC_GETFLAGS, FS_IOC_FSGETXATTR, FS_IOC_FIEMAP
}

// descriptorControls are the fcntl commands: duplicates, flags, locks, the size
// of a pipe, seals and the questions. An owner or a signal of a descriptor, a
// lease and a notice of a directory are missing.
var descriptorControls = []uint32{0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 16, 36, 37, 38, 1025, 1027, 1028, 1030, 1031, 1032, 1033, 1034}

// scheduleSharing is the prctl that puts another process into a core group.
const scheduleSharing = 62

// namespaces are the clone flags that open a new one.
const namespaces = 0x7e020000

// newListener is the flag with which a filter asks for its own listener.
const newListener = 0x8

// program is the whole filter. signals reports that the kernel confines
// signals itself.
func program(architecture string, signals bool) ([]instruction, error) {
	m, ok := machineFor(architecture)
	if !ok {
		return nil, refuse(Confined)
	}
	b := &builder{machine: m}
	// Another architecture has other numbers: a 32-bit entry would pass every
	// rule below under a different name.
	b.add(instruction{bpfLoad, 0, 0, dataArchitecture}, instruction{bpfEqual, 1, 0, m.architecture}, answer(actionKill))
	b.add(instruction{bpfLoad, 0, 0, dataCall})
	if m.foreign {
		b.add(instruction{bpfAtMost, 0, 1, foreignCalls - 1}, answer(actionKill))
	}
	b.add(instruction{bpfAtMost, 0, 1, lastCall}, answer(actionError|errorNoCall))
	b.always(denied, actionError|errorPermission)
	b.always(unsupported, actionError|errorUnsupported)
	b.always(notified, actionNotify)
	// clone3 hides its flags behind a pointer; a C library falls back to clone.
	b.always([]string{"clone3"}, actionError|errorNoCall)
	b.call("clone", argument(0), instruction{bpfAnd, 0, 0, namespaces}, instruction{bpfEqual, 0, 1, 0}, answer(actionAllow), answer(actionError|errorPermission))
	// Between two filters that notify, the newer one is asked. A command with a
	// listener of its own could let a metadata change run without the
	// supervisor, so it gets none. Any other filter of its own only takes away.
	b.call("seccomp", argument(1), instruction{bpfAnd, 0, 0, newListener}, instruction{bpfEqual, 0, 1, 0}, answer(actionAllow), answer(actionError|errorPermission))
	// A connected pair is not a network, but only its stream forms are closed:
	// a datagram end can still name another socket.
	b.call("socketpair", argument(0), instruction{bpfEqual, 0, 4, 1}, argument(1), instruction{bpfAnd, 0, 0, 0xf},
		instruction{bpfEqual, 2, 0, 1}, instruction{bpfEqual, 1, 0, 5}, answer(actionError|errorPermission), answer(actionAllow))
	for _, rule := range ownOnly {
		var block []instruction
		for index, value := range rule.own {
			block = append(block, argument(index), instruction{bpfEqual, 0, uint8(2*(len(rule.own)-index) - 1), value})
		}
		b.call(rule.name, append(block, answer(actionAllow), answer(actionError|errorPermission))...)
	}
	b.only("ioctl", deviceControls, errorNoTerminal)
	b.only("fcntl", descriptorControls, errorInvalid)
	b.call("prctl", argument(0), instruction{bpfEqual, 0, 1, scheduleSharing}, answer(actionError|errorPermission), answer(actionAllow))
	if !signals {
		b.always(signalling, actionError|errorPermission)
	}
	b.add(answer(actionAllow))
	if b.missing != "" {
		return nil, refuse(Confined)
	}
	return b.out, nil
}

func answer(action uint32) instruction {
	return instruction{bpfReturn, 0, 0, action}
}

// argument loads the low word of one argument. Every argument compared here is
// a C int, whose high word the kernel ignores too.
func argument(index int) instruction {
	return instruction{bpfLoad, 0, 0, uint32(dataArguments + 8*index)}
}

type builder struct {
	machine machine
	out     []instruction
	missing string
}

func (b *builder) add(instructions ...instruction) {
	b.out = append(b.out, instructions...)
}

// call runs block when the current call is name. The block has to answer: the
// call number is no longer loaded after it.
func (b *builder) call(name string, block ...instruction) {
	number, ok := b.machine.calls[name]
	if !ok {
		// arm64 never had the old forms of some calls.
		if !callsAbsentARM64[name] || b.machine.foreign {
			b.missing = name
		}
		return
	}
	b.add(instruction{bpfEqual, 0, uint8(len(block)), number})
	b.add(block...)
}

func (b *builder) always(names []string, action uint32) {
	for _, name := range names {
		b.call(name, answer(action))
	}
}

// only allows name when its second argument is one of values. The kernel reads
// that argument as 32 bits, and argument loads the same ones.
func (b *builder) only(name string, values []uint32, refusal uint32) {
	block := []instruction{argument(1)}
	for i, value := range values {
		block = append(block, instruction{bpfEqual, uint8(len(values) - i), 0, value})
	}
	b.call(name, append(block, answer(actionError|refusal), answer(actionAllow))...)
}

var callsAbsentARM64 = map[string]bool{
	"chmod":     true,
	"chown":     true,
	"lchown":    true,
	"utime":     true,
	"utimes":    true,
	"futimesat": true,
}

var callsAMD64 = map[string]uint32{
	"socket":             41,
	"connect":            42,
	"accept":             43,
	"accept4":            288,
	"bind":               49,
	"listen":             50,
	"socketpair":         53,
	"io_uring_setup":     425,
	"io_uring_enter":     426,
	"io_uring_register":  427,
	"ptrace":             101,
	"process_vm_readv":   310,
	"process_vm_writev":  311,
	"pidfd_getfd":        438,
	"perf_event_open":    298,
	"bpf":                321,
	"userfaultfd":        323,
	"mount":              165,
	"umount2":            166,
	"pivot_root":         155,
	"chroot":             161,
	"move_mount":         429,
	"open_tree":          428,
	"open_tree_attr":     467,
	"fsopen":             430,
	"fsconfig":           431,
	"fsmount":            432,
	"fspick":             433,
	"mount_setattr":      442,
	"unshare":            272,
	"setns":              308,
	"name_to_handle_at":  303,
	"open_by_handle_at":  304,
	"fanotify_init":      300,
	"fanotify_mark":      301,
	"inotify_add_watch":  254,
	"add_key":            248,
	"request_key":        249,
	"keyctl":             250,
	"shmget":             29,
	"shmat":              30,
	"shmctl":             31,
	"semget":             64,
	"semop":              65,
	"semctl":             66,
	"semtimedop":         220,
	"msgget":             68,
	"msgsnd":             69,
	"msgrcv":             70,
	"msgctl":             71,
	"mq_open":            240,
	"mq_unlink":          241,
	"syslog":             103,
	"setxattr":           188,
	"lsetxattr":          189,
	"fsetxattr":          190,
	"removexattr":        197,
	"lremovexattr":       198,
	"fremovexattr":       199,
	"setxattrat":         463,
	"removexattrat":      466,
	"chmod":              90,
	"fchmod":             91,
	"fchmodat":           268,
	"fchmodat2":          452,
	"chown":              92,
	"lchown":             94,
	"fchown":             93,
	"fchownat":           260,
	"utime":              132,
	"utimes":             235,
	"futimesat":          261,
	"utimensat":          280,
	"getxattr":           191,
	"lgetxattr":          192,
	"listxattr":          194,
	"llistxattr":         195,
	"getxattrat":         464,
	"listxattrat":        465,
	"kcmp":               312,
	"process_madvise":    440,
	"statmount":          457,
	"listmount":          458,
	"quotactl":           179,
	"quotactl_fd":        443,
	"migrate_pages":      256,
	"move_pages":         279,
	"get_robust_list":    274,
	"clone":              56,
	"clone3":             435,
	"ioctl":              16,
	"fcntl":              72,
	"seccomp":            317,
	"prctl":              157,
	"prlimit64":          302,
	"sched_setaffinity":  203,
	"sched_setparam":     142,
	"sched_setscheduler": 144,
	"sched_setattr":      314,
	"ioprio_set":         251,
	"setpriority":        141,
	"kill":               62,
	"tkill":              200,
	"tgkill":             234,
	"rt_sigqueueinfo":    129,
	"rt_tgsigqueueinfo":  297,
	"pidfd_send_signal":  424,
	"process_mrelease":   448,
}

var callsARM64 = map[string]uint32{
	"socket":             198,
	"connect":            203,
	"accept":             202,
	"accept4":            242,
	"bind":               200,
	"listen":             201,
	"socketpair":         199,
	"io_uring_setup":     425,
	"io_uring_enter":     426,
	"io_uring_register":  427,
	"ptrace":             117,
	"process_vm_readv":   270,
	"process_vm_writev":  271,
	"pidfd_getfd":        438,
	"perf_event_open":    241,
	"bpf":                280,
	"userfaultfd":        282,
	"mount":              40,
	"umount2":            39,
	"pivot_root":         41,
	"chroot":             51,
	"move_mount":         429,
	"open_tree":          428,
	"open_tree_attr":     467,
	"fsopen":             430,
	"fsconfig":           431,
	"fsmount":            432,
	"fspick":             433,
	"mount_setattr":      442,
	"unshare":            97,
	"setns":              268,
	"name_to_handle_at":  264,
	"open_by_handle_at":  265,
	"fanotify_init":      262,
	"fanotify_mark":      263,
	"inotify_add_watch":  27,
	"add_key":            217,
	"request_key":        218,
	"keyctl":             219,
	"shmget":             194,
	"shmat":              196,
	"shmctl":             195,
	"semget":             190,
	"semop":              193,
	"semctl":             191,
	"semtimedop":         192,
	"msgget":             186,
	"msgsnd":             189,
	"msgrcv":             188,
	"msgctl":             187,
	"mq_open":            180,
	"mq_unlink":          181,
	"syslog":             116,
	"setxattr":           5,
	"lsetxattr":          6,
	"fsetxattr":          7,
	"removexattr":        14,
	"lremovexattr":       15,
	"fremovexattr":       16,
	"setxattrat":         463,
	"removexattrat":      466,
	"fchmod":             52,
	"fchmodat":           53,
	"fchmodat2":          452,
	"fchown":             55,
	"fchownat":           54,
	"utimensat":          88,
	"getxattr":           8,
	"lgetxattr":          9,
	"listxattr":          11,
	"llistxattr":         12,
	"getxattrat":         464,
	"listxattrat":        465,
	"kcmp":               272,
	"process_madvise":    440,
	"statmount":          457,
	"listmount":          458,
	"quotactl":           60,
	"quotactl_fd":        443,
	"migrate_pages":      238,
	"move_pages":         239,
	"get_robust_list":    100,
	"clone":              220,
	"clone3":             435,
	"ioctl":              29,
	"fcntl":              25,
	"seccomp":            277,
	"prctl":              167,
	"prlimit64":          261,
	"sched_setaffinity":  122,
	"sched_setparam":     118,
	"sched_setscheduler": 119,
	"sched_setattr":      274,
	"ioprio_set":         30,
	"setpriority":        140,
	"kill":               129,
	"tkill":              130,
	"tgkill":             131,
	"rt_sigqueueinfo":    138,
	"rt_tgsigqueueinfo":  240,
	"pidfd_send_signal":  424,
	"process_mrelease":   448,
}
