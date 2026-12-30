package process

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func plainPath(v string) bool {
	return len(v) > 0 && len(v) <= 4096 && strings.HasPrefix(v, "/") && !strings.ContainsRune(v, 0) && utf8.ValidString(v)
}

func (s Seal) Valid() bool {
	if s.Full {
		return digest.Valid(s.Digest) && s.Write && plainPath(s.Cwd) && (s.WorkspaceID == "" || Identifier(s.WorkspaceID)) &&
			s.Root == "" && s.RootIdentity == (authority.RootIdentity{})
	}
	return digest.Valid(s.Digest) && Identifier(s.WorkspaceID) && plainPath(s.Root) && plainPath(s.Cwd) &&
		(s.Cwd == s.Root || strings.HasPrefix(s.Cwd, strings.TrimSuffix(s.Root, "/")+"/")) && s.RootIdentity.Device != "" && s.RootIdentity.Inode != ""
}

func (a Intent) Same(b Intent) bool {
	return a.OperationID == b.OperationID && a.Binding == b.Binding && a.Seal == b.Seal && a.Deadline.Equal(b.Deadline)
}

const MaximumInput = 1024 * 1024

const MaximumArguments = 256

const MaximumArgumentBytes = 64 * 1024

func (v Invocation) Valid() bool {
	if !Identifier(v.RuntimeID) || !Identifier(v.SessionID) || !Identifier(v.ModelID) || !Identifier(v.AdmissionID) || len(v.Input) > MaximumInput {
		return false
	}
	return ValidArguments(v.Arguments)
}

// ValidArguments charges only the script for the fixed workspace shell invocation.
// Other invocations have no producer prefix and pay for every argument.
func ValidArguments(args []string) bool {
	if len(args) > MaximumArguments {
		return false
	}
	if len(args) == 4 && slices.Equal(args[:3], []string{"--noprofile", "--norc", "-c"}) {
		args = args[3:]
	}
	size := 0
	for _, arg := range args {
		if !utf8.ValidString(arg) || strings.ContainsRune(arg, 0) {
			return false
		}
		size += len(arg)
		if size > MaximumArgumentBytes {
			return false
		}
	}
	return true
}

func (a Invocation) Same(b Invocation) bool {
	return a.RuntimeID == b.RuntimeID && a.SessionID == b.SessionID && a.ModelID == b.ModelID && a.AdmissionID == b.AdmissionID && slices.Equal(a.Arguments, b.Arguments) && slices.Equal(a.Input, b.Input)
}
