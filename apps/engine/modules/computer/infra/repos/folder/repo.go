//go:build darwin || linux

package folder

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/descriptor"
)

// The bounds the desktop read its records under.
const (
	recordBytes    = 64 * 1024
	journalEntries = 4096
	writtenBytes   = 8 * 1024 * 1024
)

// Who the desktop admitted every edit as. With the operation and the Computer
// generation they are the identity whose digest names a record.
const (
	admittedOwner       = "owner-desktop"
	admittedSession     = "desktop-computer-session"
	admittedTask        = "desktop-computer-task"
	admittedParticipant = "desktop-main"
)

var unreadable = errors.New("historical mutation journal cannot be read")

// folderName is the folder under the state directory that holds the journal.
const folderName = "workspace-mutations"

// New names the journal of the state directory: its workspace-mutations folder.
func New(state string) Repo {
	return Repo{Root: filepath.Join(state, folderName)}
}

// Repo reads the mutation journal the desktop wrote itself, at Root. It
// creates, repairs and removes nothing.
type Repo struct {
	Root string
	// user stands in for this process's user in a test.
	user func() int
}

var _ capabilityport.FolderJournal = Repo{}

// Read answers the record of one edit, nil where there is none: the desktop
// wrote a record before it ran an edit, so no record means the edit was never
// admitted. Whatever cannot be read safely is an error.
func (j Repo) Read(ctx context.Context, held delivery.Pending) (*capabilityport.FolderRecorded, error) {
	if ctx.Err() != nil || !filepath.IsAbs(j.Root) || !folder.Identifier(held.OperationID) || held.ComputerGeneration == 0 {
		return nil, unreadable
	}
	records := filepath.Join(j.Root, "mutations")
	directories := []string{j.Root, records}
	before := make([]unix.Stat_t, len(directories))
	for i, path := range directories {
		found, err := j.directory(path)
		if errors.Is(err, unix.ENOENT) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		before[i] = found
	}
	// The identifier's alphabet needs no escaping, so these are the bytes the
	// desktop digested.
	identity := `["` + held.OperationID + `","` + admittedOwner + `","` + admittedSession + `","` + admittedTask + `",` +
		strconv.FormatUint(held.ComputerGeneration, 10) + `,"` + admittedParticipant + `"]`
	name := digest.Of([]byte(identity)) + ".json"
	if err := settled(records, "."+name+".tmp-"); err != nil {
		return nil, err
	}
	raw, err := j.file(filepath.Join(records, name))
	if err != nil {
		return nil, err
	}
	// Nothing was written or renamed while the record was looked for.
	for i, path := range directories {
		after, err := j.directory(path)
		if err != nil || !unchanged(before[i], after) {
			return nil, unreadable
		}
	}
	if raw == nil {
		return nil, nil
	}
	return decode(raw, held)
}

func (j Repo) owns(found unix.Stat_t) bool {
	user := os.Geteuid
	if j.user != nil {
		user = j.user
	}
	return int(found.Uid) == user() && found.Mode&0o077 == 0
}

// directory is a private directory of this user at its own canonical path.
func (j Repo) directory(path string) (unix.Stat_t, error) {
	var found unix.Stat_t
	if err := unix.Lstat(path, &found); err != nil {
		return found, err
	}
	if found.Mode&unix.S_IFMT != unix.S_IFDIR || !j.owns(found) {
		return found, unreadable
	}
	if spelled, err := canonical(path); err != nil || spelled != path {
		return found, unreadable
	}
	return found, nil
}

func unchanged(a, b unix.Stat_t) bool {
	return descriptor.Same(a, b) && a.Mode == b.Mode && a.Uid == b.Uid && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// settled reports that no write of the record is under way or was left behind,
// in a directory small enough to be looked through.
func settled(records, temporary string) error {
	directory, err := os.Open(records)
	if err != nil {
		return err
	}
	defer directory.Close()
	for count := 0; ; {
		names, err := directory.Readdirnames(256)
		count += len(names)
		if count > journalEntries || slices.ContainsFunc(names, func(name string) bool { return strings.HasPrefix(name, temporary) }) {
			return unreadable
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// file is the bytes of a private, single, regular file of this user that stood
// still while it was read; nil where there is none.
func (j Repo) file(path string) ([]byte, error) {
	// Without O_NONBLOCK a pipe at the path would hold the open.
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	handle := os.NewFile(uintptr(fd), path)
	defer handle.Close()
	private := func(found unix.Stat_t, err error) bool {
		return err == nil && found.Mode&unix.S_IFMT == unix.S_IFREG && found.Nlink == 1 &&
			found.Size >= 1 && found.Size <= recordBytes && j.owns(found)
	}
	// Each status is read on a line of its own: in one call with the struct it
	// fills, the order of the two is not defined.
	var before, after, named unix.Stat_t
	if err := unix.Fstat(fd, &before); !private(before, err) {
		return nil, unreadable
	}
	raw, err := io.ReadAll(io.LimitReader(handle, recordBytes+1))
	if err != nil {
		return nil, err
	}
	held := unix.Fstat(fd, &after)
	found := unix.Lstat(path, &named)
	if !private(after, held) || !private(named, found) || int64(len(raw)) != before.Size {
		return nil, unreadable
	}
	for _, now := range []unix.Stat_t{after, named} {
		if !descriptor.Same(now, before) || now.Size != before.Size || now.Mtim != before.Mtim || now.Ctim != before.Ctim {
			return nil, unreadable
		}
	}
	return raw, nil
}

// object is a JSON object with exactly these members.
func object(raw json.RawMessage, members ...string) (map[string]json.RawMessage, bool) {
	var found map[string]json.RawMessage
	if json.Unmarshal(raw, &found) != nil || len(found) != len(members) {
		return nil, false
	}
	for _, member := range members {
		if _, there := found[member]; !there {
			return nil, false
		}
	}
	return found, true
}

func text(raw json.RawMessage) (string, bool) {
	var found *string
	if json.Unmarshal(raw, &found) != nil || found == nil {
		return "", false
	}
	return *found, true
}

// bounded is a text of 1 to most UTF-16 units, as the desktop counted them.
func bounded(raw json.RawMessage, most int) (string, bool) {
	found, ok := text(raw)
	length := len(utf16.Encode([]rune(found)))
	return found, ok && length >= 1 && length <= most
}

func whole(raw json.RawMessage, most uint64) (uint64, bool) {
	var found *float64
	if json.Unmarshal(raw, &found) != nil || found == nil || *found < 0 || *found != math.Trunc(*found) || *found > float64(most) {
		return 0, false
	}
	return uint64(*found), true
}

func digestOf(raw json.RawMessage) (string, bool) {
	found, ok := text(raw)
	return found, ok && folder.Digest(found)
}

func oneOf(raw json.RawMessage, allowed []string) (string, bool) {
	found, ok := text(raw)
	return found, ok && slices.Contains(allowed, found)
}

// The codes and sources a record of a failure could carry.
var (
	mutationCodes = []string{
		"WORKSPACE_INVALID_REQUEST", "WORKSPACE_POLICY_TOO_LARGE", "WORKSPACE_MUTATION_CANCELLED",
		"WORKSPACE_HELPER_UNTRUSTED", "WORKSPACE_INTERPRETER_UNTRUSTED", "WORKSPACE_PATH_REFUSED",
		"WORKSPACE_ROOT_CHANGED", "WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_A_FILE", "WORKSPACE_FILE_TOO_LARGE",
		"WORKSPACE_MUTATION_CONFLICT", "WORKSPACE_NOT_TEXT", "WORKSPACE_EDIT_NO_MATCH", "WORKSPACE_EDIT_NOT_UNIQUE",
		"WORKSPACE_EDIT_OVERLAP", "WORKSPACE_HELPER_FAILED",
		// Written by the release after this one; read here already.
		"WORKSPACE_METADATA_NOT_KEPT",
		"AUTHORITY_OWNER_MISMATCH", "AUTHORITY_TASK_MISMATCH", "AUTHORITY_COMPUTER_MISMATCH", "AUTHORITY_EXPIRED",
		"AUTHORITY_INFLATION_DENIED", "AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_PATH_DENIED", "AUTHORITY_NETWORK_DENIED",
		"AUTHORITY_COMMAND_DENIED", "AUTHORITY_MUTATION_OWNERSHIP_DENIED",
	}
	failureSources = []string{
		"native-workspace", "operation-store", "computer-approval", "task-admission", "task-grant", "owner-restriction",
		"role", "computer-policy", "native-host",
	}
	storeSources = []string{"native-workspace", "operation-store"}
)

// decode reads one record as strictly as the desktop did and checks that it is
// of this edit.
func decode(raw []byte, held delivery.Pending) (*capabilityport.FolderRecorded, error) {
	envelope, ok := object(raw, "schemaVersion", "kind", "record")
	if !ok {
		return nil, unreadable
	}
	version, versioned := whole(envelope["schemaVersion"], 1)
	_, kinded := oneOf(envelope["kind"], []string{"workspace_mutation"})
	record, ok := object(envelope["record"], "identity", "workspaceId", "requestDigest", "phase", "outcome")
	if !versioned || version != 1 || !kinded || !ok {
		return nil, unreadable
	}
	identity, ok := object(record["identity"], "operationId", "ownerId", "sessionId", "taskId", "taskEpoch", "participantId")
	if !ok {
		return nil, unreadable
	}
	for member, admitted := range map[string]string{
		"operationId":   held.OperationID,
		"ownerId":       admittedOwner,
		"sessionId":     admittedSession,
		"taskId":        admittedTask,
		"participantId": admittedParticipant,
	} {
		if found, ok := text(identity[member]); !ok || found != admitted {
			return nil, unreadable
		}
	}
	epoch, counted := whole(identity["taskEpoch"], 1<<53-1)
	workspace, named := bounded(record["workspaceId"], 160)
	_, digested := digestOf(record["requestDigest"])
	if !counted || epoch != held.ComputerGeneration || !named || workspace != held.WorkspaceID || !digested {
		return nil, unreadable
	}
	phase, _ := text(record["phase"])
	found := &capabilityport.FolderRecorded{Phase: phase}
	switch phase {
	case "prepared":
		if string(record["outcome"]) != "null" {
			return nil, unreadable
		}
	case "completed":
		if found.Written, ok = receipt(record["outcome"]); !ok || found.Written.RelativePath != held.RelativePath {
			return nil, unreadable
		}
	case "failed", "outcome_unknown":
		codes, sources := mutationCodes, failureSources
		if phase == "outcome_unknown" {
			codes, sources = []string{folder.CodeMutationUnknown}, storeSources
		}
		outcome, ok := object(record["outcome"], "code", "source")
		if !ok {
			return nil, unreadable
		}
		code, coded := oneOf(outcome["code"], codes)
		if _, sourced := oneOf(outcome["source"], sources); !coded || !sourced {
			return nil, unreadable
		}
		found.Failure = code
	default:
		return nil, unreadable
	}
	return found, nil
}

// receipt is what a completed record says it wrote.
func receipt(raw json.RawMessage) (*mutation.Receipt, bool) {
	outcome, ok := object(raw, "receipt")
	if !ok {
		return nil, false
	}
	found, ok := object(outcome["receipt"], "kind", "operation", "relativePath", "bytes", "replacements", "beforeSha256", "afterSha256")
	if !ok {
		return nil, false
	}
	_, kinded := oneOf(found["kind"], []string{"workspace.mutation"})
	operation, operated := oneOf(found["operation"], []string{"edit", "write"})
	relative, placed := bounded(found["relativePath"], 4096)
	size, sized := whole(found["bytes"], writtenBytes)
	replacements, replaced := whole(found["replacements"], 256)
	after, digested := digestOf(found["afterSha256"])
	var before *string
	if string(found["beforeSha256"]) != "null" {
		earlier, ok := digestOf(found["beforeSha256"])
		if !ok {
			return nil, false
		}
		before = &earlier
	}
	if !kinded || !operated || !placed || !sized || !replaced || !digested {
		return nil, false
	}
	return &mutation.Receipt{
		RelativePath: relative,
		Operation:    mutation.Kind(operation),
		Bytes:        size,
		Replacements: uint32(replacements),
		BeforeSHA256: before,
		AfterSHA256:  after,
	}, true
}
