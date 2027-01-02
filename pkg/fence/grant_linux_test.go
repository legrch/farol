package fence

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestRightsMatchTheKernelsHeader(t *testing.T) {
	for name, pair := range map[string][2]uint64{
		"execute":  {fsExecute, unix.LANDLOCK_ACCESS_FS_EXECUTE},
		"write":    {fsWriteFile, unix.LANDLOCK_ACCESS_FS_WRITE_FILE},
		"read":     {fsReadFile, unix.LANDLOCK_ACCESS_FS_READ_FILE},
		"list":     {fsReadDir, unix.LANDLOCK_ACCESS_FS_READ_DIR},
		"rmdir":    {fsRemoveDir, unix.LANDLOCK_ACCESS_FS_REMOVE_DIR},
		"unlink":   {fsRemoveFile, unix.LANDLOCK_ACCESS_FS_REMOVE_FILE},
		"char":     {fsMakeChar, unix.LANDLOCK_ACCESS_FS_MAKE_CHAR},
		"mkdir":    {fsMakeDir, unix.LANDLOCK_ACCESS_FS_MAKE_DIR},
		"create":   {fsMakeReg, unix.LANDLOCK_ACCESS_FS_MAKE_REG},
		"socket":   {fsMakeSock, unix.LANDLOCK_ACCESS_FS_MAKE_SOCK},
		"fifo":     {fsMakeFifo, unix.LANDLOCK_ACCESS_FS_MAKE_FIFO},
		"block":    {fsMakeBlock, unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK},
		"symlink":  {fsMakeSym, unix.LANDLOCK_ACCESS_FS_MAKE_SYM},
		"refer":    {fsRefer, unix.LANDLOCK_ACCESS_FS_REFER},
		"truncate": {fsTruncate, unix.LANDLOCK_ACCESS_FS_TRUNCATE},
		"ioctl":    {fsIoctlDev, unix.LANDLOCK_ACCESS_FS_IOCTL_DEV},
		"bind":     {netBindTCP, unix.LANDLOCK_ACCESS_NET_BIND_TCP},
		"connect":  {netConnectTCP, unix.LANDLOCK_ACCESS_NET_CONNECT_TCP},
		"abstract": {scopeAbstractSocket, unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET},
		"signal":   {scopeSignal, unix.LANDLOCK_SCOPE_SIGNAL},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s: %#x, want %#x", name, pair[0], pair[1])
		}
	}
}

func TestTheKernelAcceptsTheRuleset(t *testing.T) {
	r, err := rulesetFor(landlockVersion())
	if err != nil {
		t.Skip("NOT RUN: this kernel cannot fence a command")
	}
	rules, err := createRuleset(r)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(rules)
	directory, err := openPlain("/usr", unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(directory)
	if err := allow(rules, directory, treeRights(Read)); err != nil {
		t.Fatal(err)
	}
	if allow(rules, directory, 0) == nil || allow(rules, -1, fsReadFile) == nil || restrict(-1) == nil {
		t.Fatal("a rule without a right or a directory")
	}
}
