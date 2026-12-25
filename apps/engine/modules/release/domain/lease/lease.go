// Package lease holds the rules of the lease of an extraction: a disposable
// folder that a verified package is unpacked in. The lease is the durable proof
// of who owns the folder, and a later process removes the folder on that proof
// alone. The desktop writes and reads the same record.
package lease

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
)

const (
	// Prefix begins the name of every extraction.
	Prefix = "farol-update-verify-"
	// File is the name of the lease in its extraction.
	File = "lease.json"
	// MaxBytes bounds a lease.
	MaxBytes = 16384

	schema         = "farol.update-extraction-lease/1"
	maxHandleUnits = 4096
	maxZoneUnits   = 128
	maxChildren    = 16
	// A lease may be written by a clock a little off this one; beyond that no
	// Farol wrote it.
	clockSkew = 5 * 60_000
	// A process start has a resolution of one second.
	startSkew = 2_000
)

// Step is how far the extraction got. Announced is written before a child exists
// and Listed once its process id is in the record, so only an announced lease
// can have a child that it does not name.
type Step string

// The steps.
const (
	Created   Step = "created"
	Announced Step = "spawning"
	Listed    Step = "spawned"
)

// Child is a process the extraction started. Started is what ps printed for it
// and StartedAt the same instant in epoch milliseconds; either is nil when it is
// not known.
type Child struct {
	PID       int64   `json:"pid"`
	Started   *string `json:"processStart"`
	StartedAt *int64  `json:"startedAtMs"`
}

// Lease is the record. Zone is the TZ of the process that wrote it: a start reads
// as another instant under another one. The times are in epoch milliseconds.
type Lease struct {
	Schema         string  `json:"schema"`
	OwnerPID       int64   `json:"ownerPid"`
	OwnerStarted   string  `json:"ownerProcessStart"`
	OwnerStartedAt *int64  `json:"ownerStartedAtMs"`
	Handle         string  `json:"handle"`
	Zone           *string `json:"zone"`
	Step           Step    `json:"phase"`
	CreatedAt      int64   `json:"createdAt"`
	UpdatedAt      int64   `json:"updatedAt"`
	Children       []Child `json:"children"`
}

// New is the lease of an extraction that has started no child yet.
func New(owner Child, handle string, zone *string, now int64) Lease {
	started := ""
	if owner.Started != nil {
		started = *owner.Started
	}
	return Lease{
		Schema: schema, OwnerPID: owner.PID, OwnerStarted: started, OwnerStartedAt: owner.StartedAt,
		Handle: handle, Zone: zone, Step: Created, CreatedAt: now, UpdatedAt: now, Children: []Child{},
	}
}

// Announce says that a child is about to be started.
func (l Lease) Announce(now int64) Lease {
	l.Step, l.UpdatedAt = Announced, now
	return l
}

// List names a child that was just started. Its start is not read yet.
func (l Lease) List(pid, now int64) Lease {
	l.Step, l.UpdatedAt = Listed, now
	l.Children = append(slices.Clone(l.Children), Child{PID: pid})
	return l
}

// Identify fills in the start of a listed child.
func (l Lease) Identify(child Child, now int64) Lease {
	l.UpdatedAt = now
	l.Children = slices.Clone(l.Children)
	for i := range l.Children {
		if l.Children[i].PID == child.PID {
			l.Children[i] = child
		}
	}
	return l
}

// Encode is the record as the desktop writes it: one line of JSON.
func (l Lease) Encode() ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(l); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

var (
	leaseKeys = []string{"schema", "ownerPid", "ownerProcessStart", "ownerStartedAtMs", "handle", "zone", "phase", "createdAt", "updatedAt", "children"}
	childKeys = []string{"pid", "processStart", "startedAtMs"}
)

// Decode takes exactly the record that Encode writes, and nothing beside it.
func Decode(data []byte) (Lease, bool) {
	value, _ := document.Decode(data)
	object, ok := value.(map[string]any)
	if !ok || !document.Exactly(object, leaseKeys) {
		return Lease{}, false
	}
	l := Lease{Schema: schema, Children: []Child{}}
	started, handle, zone := optional(object["ownerProcessStart"]), optional(object["handle"]), optional(object["zone"])
	phase, _ := object["phase"].(string)
	l.Step = Step(phase)
	children, listed := object["children"].([]any)
	var owned, created, updated, instant bool
	l.OwnerPID, owned = processID(object["ownerPid"])
	l.CreatedAt, created = moment(object["createdAt"])
	l.UpdatedAt, updated = moment(object["updatedAt"])
	l.OwnerStartedAt, instant = optionalMoment(object["ownerStartedAtMs"])
	if object["schema"] != schema || !owned || !created || !updated || !instant || !listed || len(children) > maxChildren ||
		started == nil || !ValidStart(*started) ||
		handle == nil || *handle == "" || document.Units(*handle) > maxHandleUnits ||
		(zone == nil && object["zone"] != nil) || (zone != nil && document.Units(*zone) > maxZoneUnits) ||
		!slices.Contains([]Step{Created, Announced, Listed}, l.Step) {
		return Lease{}, false
	}
	l.OwnerStarted, l.Handle, l.Zone = *started, *handle, zone
	for _, value := range children {
		child, ok := decodeChild(value)
		if !ok {
			return Lease{}, false
		}
		l.Children = append(l.Children, child)
	}
	return l, true
}

func decodeChild(value any) (Child, bool) {
	object, ok := value.(map[string]any)
	if !ok || !document.Exactly(object, childKeys) {
		return Child{}, false
	}
	pid, named := processID(object["pid"])
	started := optional(object["processStart"])
	at, instant := optionalMoment(object["startedAtMs"])
	if !named || !instant || (started == nil && object["processStart"] != nil) || (started != nil && !ValidStart(*started)) {
		return Child{}, false
	}
	return Child{PID: pid, Started: started, StartedAt: at}, true
}

func optional(value any) *string {
	if text, ok := value.(string); ok {
		return &text
	}
	return nil
}

func processID(value any) (int64, bool) {
	pid, ok := document.Whole(value)
	return pid, ok && pid >= 2
}

func moment(value any) (int64, bool) {
	at, ok := document.Whole(value)
	return at, ok && at >= 0
}

func optionalMoment(value any) (*int64, bool) {
	if value == nil {
		return nil, true
	}
	at, ok := moment(value)
	return &at, ok
}

// Consistent is whether the record holds together as one that Farol wrote for an
// extraction under root. One that does not is no proof of anything, whatever it
// says about its owner.
func (l Lease) Consistent(root string, now int64) bool {
	if !strings.HasPrefix(l.Handle, "/") || !strings.HasPrefix(l.Handle, strings.TrimSuffix(root, "/")+"/") || !plain(l.Handle) ||
		l.CreatedAt > l.UpdatedAt || l.UpdatedAt > now+clockSkew ||
		(l.OwnerStartedAt != nil && *l.OwnerStartedAt > l.CreatedAt+startSkew) {
		return false
	}
	for _, child := range l.Children {
		// A child starts after the owner that started it, and before the lease
		// that names its start was written.
		if at := child.StartedAt; at != nil && (*at > l.UpdatedAt+startSkew || (l.OwnerStartedAt != nil && *at < *l.OwnerStartedAt-startSkew)) {
			return false
		}
	}
	return (l.Step != Created || len(l.Children) == 0) && (l.Step != Listed || len(l.Children) > 0)
}

// plain is whether an absolute path says what it names without a detour.
func plain(path string) bool {
	for _, part := range strings.Split(path, "/")[1:] {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// owner is the process that wrote the lease.
func (l Lease) owner() Child {
	return Child{PID: l.OwnerPID, Started: &l.OwnerStarted, StartedAt: l.OwnerStartedAt}
}
