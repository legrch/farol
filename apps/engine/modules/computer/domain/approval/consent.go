package approval

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"unicode/utf16"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Consent is the canonical document of the owner's own choices: folders, access,
// restrictions and command and file policy, as upper limits. Readiness,
// generations, folder identities and check evidence are not choices and are
// absent. The bytes are the ones the desktop has always hashed, and they are
// stored as a digest in the stop journal, so their order and spelling are frozen.
func Consent(computer snapshot.Computer) []byte {
	workspaces := slices.Clone(computer.Workspaces)
	slices.SortStableFunc(workspaces, func(a, b snapshot.Workspace) int { return compare(a.WorkspaceID, b.WorkspaceID) })

	out := []byte(`{"schema":1,"ownerId":`)
	out = codec.Quote(out, owner)
	out = append(out, `,"computerId":`...)
	out = codec.Quote(out, computer.ComputerID)
	out = append(out, `,"workspaces":[`...)
	write := false
	for i, workspace := range workspaces {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, `{"workspaceId":`...)
		out = codec.Quote(out, workspace.WorkspaceID)
		out = append(out, `,"root":`...)
		out = codec.Quote(out, workspace.Root)
		out = append(out, `,"access":`...)
		out = codec.Quote(out, string(workspace.Access))
		excluded := slices.Clone(workspace.ExcludedPaths)
		slices.SortFunc(excluded, compare)
		out = append(out, `,"excludedPaths":`...)
		out = list(out, excluded)
		out = append(out, `,"gitHistoryApproved":`...)
		out = strconv.AppendBool(out, stated(workspace.GitHistoryApproved))
		out = append(out, '}')
		write = write || workspace.Access == authority.WriteAccess
	}
	var limits []string
	if len(workspaces) > 0 {
		limits = append(limits, string(authority.List), string(authority.Read), string(authority.Search))
		if computer.Commands != authority.NoCommands {
			limits = append(limits, string(authority.Verify))
		}
	}
	if computer.Commands == authority.FullCommands || (len(workspaces) > 0 && computer.Commands == authority.WorkspaceCommands && computer.FilePolicy == authority.RootScopedFiles) {
		limits = append(limits, string(authority.Shell))
	}
	if write {
		limits = append(limits, string(authority.Write))
	}
	out = append(out, `],"capabilityLimits":`...)
	out = list(out, limits)
	out = append(out, `,"network":`...)
	out = codec.Quote(out, string(computer.Commands.Network()))
	out = append(out, `,"commands":`...)
	out = codec.Quote(out, string(computer.Commands))
	out = append(out, `,"filePolicy":`...)
	out = codec.Quote(out, string(computer.FilePolicy))
	return append(out, '}')
}

// Digest identifies the consent. Two snapshots with the same digest carry the
// same owner choices, whatever changed around them.
func Digest(computer snapshot.Computer) string {
	sum := sha256.Sum256(Consent(computer))
	return hex.EncodeToString(sum[:])
}

// compare orders by UTF-16 code units, which is how the desktop sorted. Byte
// order differs from it above U+D7FF.
func compare(a, b string) int {
	return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
}

func list(out []byte, values []string) []byte {
	out = append(out, '[')
	for i, value := range values {
		if i > 0 {
			out = append(out, ',')
		}
		out = codec.Quote(out, value)
	}
	return append(out, ']')
}
