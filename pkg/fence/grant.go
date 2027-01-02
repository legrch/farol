package fence

// The Landlock rights of linux/landlock.h, named here so that the rules are
// computed and tested on every platform.
const (
	fsExecute uint64 = 1 << iota
	fsWriteFile
	fsReadFile
	fsReadDir
	fsRemoveDir
	fsRemoveFile
	fsMakeChar
	fsMakeDir
	fsMakeReg
	fsMakeSock
	fsMakeFifo
	fsMakeBlock
	fsMakeSym
	fsRefer
	fsTruncate
	fsIoctlDev
)

const (
	netBindTCP uint64 = 1 << iota
	netConnectTCP
)

const (
	scopeAbstractSocket uint64 = 1 << iota
	scopeSignal
)

// minimumLandlock is the first version that covers links between directories
// (2), truncation (3) and TCP (4); its kernel also has fchmodat2, which the
// supervisor needs. Ubuntu 24.04 has it from its first kernel.
const minimumLandlock = 4

// ruleset is what a version of Landlock is asked to handle: everything it
// knows, so that a right no rule names is denied.
type ruleset struct {
	files   uint64
	network uint64
	scoped  uint64
	// signals reports that the kernel confines signals to the command's own
	// processes. Without it the filter denies sending any.
	signals bool
}

func rulesetFor(version int) (ruleset, error) {
	if version < minimumLandlock {
		return ruleset{}, refuse(Confined)
	}
	r := ruleset{
		files:   fsTruncate<<1 - 1,
		network: netBindTCP | netConnectTCP,
	}
	if version >= 5 {
		r.files |= fsIoctlDev
	}
	if version >= 6 {
		r.scoped, r.signals = scopeAbstractSocket|scopeSignal, true
	}
	return r, nil
}

// treeRights are the rights below one directory. No tree may create a device
// or a socket.
func treeRights(access Access) uint64 {
	const read = fsReadFile | fsReadDir
	const change = fsWriteFile | fsTruncate | fsRemoveDir | fsRemoveFile | fsMakeDir | fsMakeReg | fsMakeFifo | fsMakeSym | fsRefer
	switch access {
	case Read:
		return read | fsExecute
	case Write:
		return read | fsExecute | change
	case Private:
		return read | change
	}
	return 0
}

// fileRights are the rights on one file or device.
func fileRights(write bool) uint64 {
	if write {
		return fsReadFile | fsWriteFile | fsTruncate
	}
	return fsReadFile
}
