package audit

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
)

const (
	recentRejections = 5
	rejectionIssues  = 4
)

// Issue is one schema path a rejected entry failed at.
type Issue struct {
	Path string `json:"path"`
	Code string `json:"code"`
}

// Rejection is what the log refused to take, as facts only.
type Rejection struct {
	Kind   string  `json:"kind"`
	Issues []Issue `json:"issues"`
}

// Counters is what one writer could not record, in the order its file holds.
type Counters struct {
	UnmappedCodes              int64       `json:"unmappedCodes"`
	RejectedMetadata           int64       `json:"rejectedMetadata"`
	RecentRejections           []Rejection `json:"recentRejections"`
	WriteFailures              int64       `json:"writeFailures"`
	DroppedEntries             int64       `json:"droppedEntries"`
	UnrecordedUncertainEntries int64       `json:"unrecordedUncertainEntries"`
}

// Add folds other into the totals, keeping the newest rejections.
func (c *Counters) Add(other Counters) {
	c.UnmappedCodes += other.UnmappedCodes
	c.RejectedMetadata += other.RejectedMetadata
	c.RecentRejections = append(c.RecentRejections, other.RecentRejections...)
	if extra := len(c.RecentRejections) - recentRejections; extra > 0 {
		c.RecentRejections = slices.Clone(c.RecentRejections[extra:])
	}
	c.WriteFailures += other.WriteFailures
	c.DroppedEntries += other.DroppedEntries
	c.UnrecordedUncertainEntries += other.UnrecordedUncertainEntries
}

func bounded(raw json.RawMessage, limit int) (string, bool) {
	value, ok := text(raw)
	return value, ok && units(value) <= limit
}

func list(raw json.RawMessage, limit int) ([]json.RawMessage, bool) {
	var values []json.RawMessage
	if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &values) != nil {
		return nil, false
	}
	return values, len(values) <= limit
}

func parseRejection(raw json.RawMessage) (Rejection, bool) {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"kind", "issues"}) {
		return Rejection{}, false
	}
	kind, known := bounded(in["kind"], 80)
	issues, listed := list(in["issues"], rejectionIssues)
	if !known || !listed {
		return Rejection{}, false
	}
	out := Rejection{Kind: kind, Issues: []Issue{}}
	for _, value := range issues {
		issue, ok := members(value)
		if !ok || !issue.closed([]string{"path", "code"}) {
			return Rejection{}, false
		}
		path, pathOK := bounded(issue["path"], 120)
		code, codeOK := bounded(issue["code"], 40)
		if !pathOK || !codeOK {
			return Rejection{}, false
		}
		out.Issues = append(out.Issues, Issue{Path: path, Code: code})
	}
	return out, true
}

// ParseCounters reads one diagnostics file. Older files hold fewer counters.
func ParseCounters(raw []byte) (Counters, bool) {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"writeFailures"}, "unmappedCodes", "rejectedMetadata", "recentRejections", "droppedEntries", "unrecordedUncertainEntries") {
		return Counters{}, false
	}
	out := Counters{RecentRejections: []Rejection{}}
	for key, target := range map[string]*int64{"unmappedCodes": &out.UnmappedCodes, "rejectedMetadata": &out.RejectedMetadata,
		"writeFailures": &out.WriteFailures, "droppedEntries": &out.DroppedEntries, "unrecordedUncertainEntries": &out.UnrecordedUncertainEntries} {
		if value, present := in[key]; present {
			parsed, ok := count(value)
			if !ok {
				return Counters{}, false
			}
			*target = parsed
		}
	}
	if value, present := in["recentRejections"]; present {
		values, ok := list(value, recentRejections)
		if !ok {
			return Counters{}, false
		}
		for _, each := range values {
			rejection, ok := parseRejection(each)
			if !ok {
				return Counters{}, false
			}
			out.RecentRejections = append(out.RecentRejections, rejection)
		}
	}
	return out, true
}

// Empty reports that there is nothing to add.
func (c Counters) Empty() bool {
	return c.UnmappedCodes == 0 && c.RejectedMetadata == 0 && len(c.RecentRejections) == 0 && c.WriteFailures == 0 &&
		c.DroppedEntries == 0 && c.UnrecordedUncertainEntries == 0
}

// Unfit counts one event whose row does not fit the schema: it is refused and
// lost, and its place in the schema is not named.
func Unfit(event Observation) Counters {
	out := Counters{RejectedMetadata: 1, DroppedEntries: 1,
		RecentRejections: []Rejection{{Kind: event.Kind, Issues: []Issue{{Path: "(root)", Code: "custom"}}}}}
	if event.Uncertain {
		out.UnrecordedUncertainEntries = 1
	}
	return out
}

// Undamaged names the entries from position cut on, in the order they were
// written, without those of a lifecycle that began before it.
func Undamaged(entries []Entry, cut int) map[string]bool {
	earlier := map[string]bool{}
	for _, entry := range entries[:cut] {
		if entry.Lifecycle != nil {
			earlier[entry.Lifecycle.ID] = true
		}
	}
	whole := map[string]bool{}
	for _, entry := range entries[cut:] {
		if entry.Lifecycle == nil || !earlier[entry.Lifecycle.ID] {
			whole[entry.ID] = true
		}
	}
	return whole
}

// Settle orders the entries oldest first, drops a start whose observation is
// among them and keeps the newest limit.
func Settle(entries []Entry, limit int) []Entry {
	observed := map[string]bool{}
	for _, entry := range entries {
		if entry.Lifecycle != nil && entry.Lifecycle.Phase == "observed" {
			observed[entry.Lifecycle.ID] = true
		}
	}
	kept := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		if entry.Lifecycle == nil || entry.Lifecycle.Phase != "started" || !observed[entry.Lifecycle.ID] {
			kept = append(kept, entry)
		}
	}
	slices.SortStableFunc(kept, func(a, b Entry) int { return cmp.Compare(a.At, b.At) })
	return kept[max(0, len(kept)-limit):]
}

// Growing is where the unterminated tail of a segment starts and how much of it
// is on disk after a concurrent append grew the file from size to after.
func Growing(read []byte, size, after int64, limits Limits) (offset int, length int64, ok bool) {
	if !(after > size && after <= limits.SegmentBytes+Slack && len(read) > 0 && read[len(read)-1] != '\n') {
		return 0, 0, false
	}
	offset = bytes.LastIndexByte(read, '\n') + 1
	length = after - int64(offset)
	return offset, length, length > 0
}

// Completed is the record a re-read of the fragment extends to a full line.
func Completed(tail, fragment []byte, length int64) ([]byte, bool) {
	newline := bytes.IndexByte(tail, '\n')
	if int64(len(tail)) != length || newline < 0 || newline < len(fragment) || !bytes.Equal(tail[:len(fragment)], fragment) {
		return nil, false
	}
	return tail[:newline], true
}
