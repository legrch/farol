package document

import (
	"regexp"
	"strconv"
	"strings"
)

// canonicalPath is an absolute path with no empty, dot or parent component.
func canonicalPath(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.ContainsRune(path, 0) {
		return false
	}
	if path == "/" {
		return true
	}
	for part := range strings.SplitSeq(path[1:], "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// journalTime is zod's datetime: UTC, seconds required, any fraction.
var journalTime = matching(`^(?:(?:\d\d[2468][048]|\d\d[13579][26]|\d\d0[48]|[02468][048]00|[13579][26]00)-02-29|\d{4}-(?:(?:0[13578]|1[02])-(?:0[1-9]|[12]\d|3[01])|(?:0[469]|11)-(?:0[1-9]|[12]\d|30)|(?:02)-(?:0[1-9]|1\d|2[0-8])))T(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d+)?Z$`)

// relative is a path below a workspace.
func relative(value string) bool {
	if value == "" || Units(value) > 4096 || strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") ||
		strings.Contains(value, `\`) {
		return false
	}
	for part := range strings.SplitSeq(value, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
		for i := range len(part) {
			if part[i] < 32 || part[i] == 127 {
				return false
			}
		}
	}
	return true
}

var rootIdentity = strict(nil, field{"device", decimal}, field{"inode", decimal})

// bounded is a canonical unsigned decimal no larger than maximum.
func bounded(maximum uint64, zero bool) check {
	shape := regexp.MustCompile(`^(?:0|[1-9][0-9]*)$`)
	return text(func(value string) bool {
		number, err := strconv.ParseUint(value, 10, 64)
		return err == nil && shape.MatchString(value) && number <= maximum && (zero || value != "0")
	})
}

var continuity = strict(nil,
	field{"schema", exactly("farol.workspace-continuity/1")},
	field{"computerId", identifier},
	field{"workspaceId", identifier},
	field{"root", absolute},
	field{"filesystem", exactly("apfs")},
	field{"volumeUuid", text(func(value string) bool {
		return volume.MatchString(value) && value != "00000000-0000-0000-0000-000000000000"
	})},
	field{"fileId", bounded(1<<64-1, false)},
	field{"birthSeconds", bounded(1<<63-1, true)},
	field{"birthNanoseconds", bounded(999_999_999, true)},
	field{"enrollment", strict(nil, field{"operationId", identifier}, field{"selectedAt", timestamp}, field{"policySha256", digest})},
)

var volume = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var accessCheck = strict(nil,
	field{"checkId", optional(identifier)},
	field{"buildId", digest},
	field{"computerGeneration", positive()},
	field{"verifiedAt", timestamp},
	field{"rootIdentity", rootIdentity},
	field{"writableByOthers", optional(exactly(true))},
)

var workspace = strict(approvedWorkspace,
	field{"workspaceId", identifier},
	field{"root", absolute},
	field{"label", trimmed(1, 120)},
	field{"access", oneOf("read", "write")},
	field{"excludedPaths", array(32, absolute)},
	field{"rootIdentity", optional(rootIdentity)},
	field{"continuity", optional(continuity)},
	field{"gitMetadata", optional(strict(nil, field{"gitDirectory", absolute}, field{"commonDirectory", absolute}))},
	field{"gitHistoryApproved", optional(boolean())},
	field{"accessCheck", optional(nullable(accessCheck))},
)

// approvedWorkspace binds continuity to the folder and keeps every exclusion
// strictly below the root.
func approvedWorkspace(w *Object) bool {
	root := w.Text("root")
	if c := w.At("continuity"); c != nil {
		if c.Text("workspaceId") != w.Text("workspaceId") || c.Text("root") != root ||
			w.At("rootIdentity") == nil || c.Text("fileId") != w.Text("rootIdentity.inode") {
			return false
		}
	}
	below := root + "/"
	if root == "/" {
		below = "/"
	}
	seen := map[any]bool{}
	for _, excluded := range w.List("excludedPaths") {
		path, _ := excluded.(string)
		if seen[path] || path == root || !strings.HasPrefix(path, below) {
			return false
		}
		seen[path] = true
	}
	return true
}

func journal(more ...field) check {
	return strict(nil, append([]field{
		{"operationId", identifier},
		{"workspaceId", identifier},
		{"relativePath", text(relative)},
		{"computerGeneration", positive()},
		{"submittedAt", journalTime},
	}, more...)...)
}

// pendingEdit reads the two journal shapes of one undelivered guarded edit.
var pendingEdit = either(
	journal(),
	journal(field{"backend", exactly("go-owner-v2")}, field{"profileId", identifier}, field{"beforeSha256", digest}),
)

var computer = strict(func(c *Object) bool {
	for _, member := range c.List("workspaces") {
		if w, _ := member.(*Object); w.At("continuity") != nil && w.Text("continuity.computerId") != c.Text("computerId") {
			return false
		}
	}
	return true
},
	field{"computerId", identifier},
	field{"generation", positive()},
	field{"name", trimmed(1, 80)},
	field{"commandGeneration", optional(either(exactly(0.0), positive()))},
	field{"commands", otherwise(func() any { return "none" }, commandsChoice)},
	field{"filePolicy", optional(oneOf("", "approved-roots-v1"))},
	field{"workspaces", array(64, workspace)},
	field{"pendingEdit", otherwise(null, nullable(pendingEdit))},
)
