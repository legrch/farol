package fence

// change is one notified metadata call, read from its arguments. Addresses
// belong to the calling process.
type change struct {
	kind changeKind
	// directory is the descriptor a relative name starts at. With no name the
	// call is about the descriptor itself.
	directory int
	name      uint64
	follow    bool
	// self allows an empty name to mean the descriptor.
	self  bool
	mode  uint32
	uid   int
	gid   int
	times uint64
	unit  timeUnit
}

type changeKind int

const (
	changeMode changeKind = iota + 1
	changeOwner
	changeTimes
)

// timeUnit is how a call passes its two times.
type timeUnit int

const (
	nanoseconds timeUnit = iota
	microseconds
	seconds
)

const (
	currentDirectory = -100
	flagNoFollow     = 0x100
	flagEmptyPath    = 0x1000
)

// changeOf reads one of the notified calls.
func changeOf(call string, a [6]uint64) (change, bool) {
	fd := func(v uint64) int { return int(int32(uint32(v))) }
	c := change{
		directory: currentDirectory,
		follow:    true,
	}
	flags := uint64(0)
	switch call {
	case "chmod":
		c.kind, c.name, c.mode = changeMode, a[0], uint32(a[1])
	case "fchmod":
		c.kind, c.directory, c.mode = changeMode, fd(a[0]), uint32(a[1])
	case "fchmodat":
		c.kind, c.directory, c.name, c.mode = changeMode, fd(a[0]), a[1], uint32(a[2])
	case "fchmodat2":
		c.kind, c.directory, c.name, c.mode, flags = changeMode, fd(a[0]), a[1], uint32(a[2]), a[3]
	case "chown", "lchown":
		c.kind, c.name, c.uid, c.gid, c.follow = changeOwner, a[0], fd(a[1]), fd(a[2]), call == "chown"
	case "fchown":
		c.kind, c.directory, c.uid, c.gid = changeOwner, fd(a[0]), fd(a[1]), fd(a[2])
	case "fchownat":
		c.kind, c.directory, c.name, c.uid, c.gid, flags = changeOwner, fd(a[0]), a[1], fd(a[2]), fd(a[3]), a[4]
	case "utime":
		c.kind, c.name, c.times, c.unit = changeTimes, a[0], a[1], seconds
	case "utimes":
		c.kind, c.name, c.times, c.unit = changeTimes, a[0], a[1], microseconds
	case "futimesat":
		c.kind, c.directory, c.name, c.times, c.unit = changeTimes, fd(a[0]), a[1], a[2], microseconds
	case "utimensat":
		c.kind, c.directory, c.name, c.times, flags = changeTimes, fd(a[0]), a[1], a[2], a[3]
	default:
		return change{}, false
	}
	if uint32(flags)&^(flagNoFollow|flagEmptyPath) != 0 {
		return change{}, false
	}
	c.follow = c.follow && flags&flagNoFollow == 0
	c.self = flags&flagEmptyPath != 0
	// Only a call that takes a descriptor may leave the name out.
	return c, c.name != 0 || c.directory != currentDirectory
}
