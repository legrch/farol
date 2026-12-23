package approval

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// Consent is the canonical document of the owner's own choices: folders, access,
// restrictions and command and file policy, as upper limits. Readiness,
// generations, folder identities and check evidence are not choices and are
// absent. The bytes are the ones the desktop has always hashed, and they are
// stored as a digest in the stop journal, so their order and spelling are frozen.
func Consent(computer settings.Computer) []byte {
	workspaces := slices.Clone(computer.Workspaces)
	slices.SortStableFunc(workspaces, func(a, b settings.Workspace) int { return compare(a.WorkspaceID, b.WorkspaceID) })

	out := []byte(`{"schema":1,"ownerId":`)
	out = quote(out, owner)
	out = append(out, `,"computerId":`...)
	out = quote(out, computer.ComputerID)
	out = append(out, `,"workspaces":[`...)
	write := false
	for i, workspace := range workspaces {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, `{"workspaceId":`...)
		out = quote(out, workspace.WorkspaceID)
		out = append(out, `,"root":`...)
		out = quote(out, workspace.Root)
		out = append(out, `,"access":`...)
		out = quote(out, string(workspace.Access))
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
		if computer.Commands == authority.WorkspaceCommands && computer.FilePolicy == authority.RootScopedFiles {
			limits = append(limits, string(authority.Shell))
		}
	}
	if write {
		limits = append(limits, string(authority.Write))
	}
	out = append(out, `],"capabilityLimits":`...)
	out = list(out, limits)
	out = append(out, `,"network":`...)
	out = quote(out, string(authority.NoNetwork))
	out = append(out, `,"commands":`...)
	out = quote(out, string(computer.Commands))
	out = append(out, `,"filePolicy":`...)
	out = quote(out, string(computer.FilePolicy))
	return append(out, '}')
}

// Digest identifies the consent. Two snapshots with the same digest carry the
// same owner choices, whatever changed around them.
func Digest(computer settings.Computer) string {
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
		out = quote(out, value)
	}
	return append(out, ']')
}

// quote spells a string as JSON.stringify does. encoding/json differs: it
// escapes U+2028 and U+2029, and by default <, > and &.
func quote(out []byte, value string) []byte {
	const digits = "0123456789abcdef"
	out = append(out, '"')
	for _, r := range value {
		switch r {
		case '"', '\\':
			out = append(out, '\\', byte(r))
		case '\b':
			out = append(out, '\\', 'b')
		case '\t':
			out = append(out, '\\', 't')
		case '\n':
			out = append(out, '\\', 'n')
		case '\f':
			out = append(out, '\\', 'f')
		case '\r':
			out = append(out, '\\', 'r')
		default:
			if r < 0x20 {
				out = append(out, '\\', 'u', '0', '0', digits[r>>4], digits[r&15])
			} else {
				out = utf8.AppendRune(out, r)
			}
		}
	}
	return append(out, '"')
}
