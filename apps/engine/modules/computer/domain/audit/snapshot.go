package audit

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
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

// Counters is what one writer could not record.
type Counters struct {
	UnmappedCodes              int64
	RejectedMetadata           int64
	RecentRejections           []Rejection
	WriteFailures              int64
	DroppedEntries             int64
	UnrecordedUncertainEntries int64
}

// SavedCounters is Counters under the names, and in the order, that a
// diagnostics file and a page of a snapshot spell them.
type SavedCounters struct {
	UnmappedCodes              int64       `json:"unmappedCodes"`
	RejectedMetadata           int64       `json:"rejectedMetadata"`
	RecentRejections           []Rejection `json:"recentRejections"`
	WriteFailures              int64       `json:"writeFailures"`
	DroppedEntries             int64       `json:"droppedEntries"`
	UnrecordedUncertainEntries int64       `json:"unrecordedUncertainEntries"`
}

// Saved is counted as it is written.
func Saved(counted Counters) SavedCounters {
	return SavedCounters(counted)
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
	value, ok := fields.Text(raw)
	return value, ok && units(value) <= limit
}

func parseRejection(raw json.RawMessage) (Rejection, bool) {
	in, ok := fields.Members(raw)
	if !ok || !in.Closed([]string{"kind", "issues"}) {
		return Rejection{}, false
	}
	kind, known := bounded(in["kind"], 80)
	issues, listed := fields.List(in["issues"], rejectionIssues)
	if !known || !listed {
		return Rejection{}, false
	}
	out := Rejection{
		Kind:   kind,
		Issues: []Issue{},
	}
	for _, value := range issues {
		issue, ok := fields.Members(value)
		if !ok || !issue.Closed([]string{"path", "code"}) {
			return Rejection{}, false
		}
		path, pathOK := bounded(issue["path"], 120)
		code, codeOK := bounded(issue["code"], 40)
		if !pathOK || !codeOK {
			return Rejection{}, false
		}
		out.Issues = append(out.Issues, Issue{
			Path: path,
			Code: code,
		})
	}
	return out, true
}

// ParseCounters reads one diagnostics file. Older files hold fewer counters.
func ParseCounters(raw []byte) (Counters, bool) {
	in, ok := fields.Members(raw)
	if !ok || !in.Closed([]string{"writeFailures"}, "unmappedCodes", "rejectedMetadata", "recentRejections", "droppedEntries", "unrecordedUncertainEntries") {
		return Counters{}, false
	}
	out := Counters{RecentRejections: []Rejection{}}
	for key, target := range map[string]*int64{
		"unmappedCodes":              &out.UnmappedCodes,
		"rejectedMetadata":           &out.RejectedMetadata,
		"writeFailures":              &out.WriteFailures,
		"droppedEntries":             &out.DroppedEntries,
		"unrecordedUncertainEntries": &out.UnrecordedUncertainEntries,
	} {
		if value, present := in[key]; present {
			parsed, ok := fields.Count(value)
			if !ok {
				return Counters{}, false
			}
			*target = parsed
		}
	}
	if value, present := in["recentRejections"]; present {
		values, ok := fields.List(value, recentRejections)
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
	out := Counters{
		RejectedMetadata: 1,
		DroppedEntries:   1,
		RecentRejections: []Rejection{{
			Kind: event.Kind,
			Issues: []Issue{{
				Path: "(root)",
				Code: "custom",
			}},
		}},
	}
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

// Held is one read of the log, kept so that its pages agree with each other.
type Held struct {
	Revision string
	// Rows are the entries as read and Entries as they are sent. A row that
	// reads as it did in the read before keeps the same bytes, by which it is
	// known in a delta.
	Rows       []Entry
	Entries    [][]byte
	Counters   []byte
	Corrupt    int64
	Incomplete bool
	// Names is the digest of the workspace names the rows were resolved under.
	Names string
	// Mark is the state of the log this was read from, empty where the read
	// stands for no later one. While the state is that one, from the time of
	// the read until Until, the log reads the same.
	Mark  string
	From  int64
	Until int64
	// Delta is what a reader of the revision Since lacked of this read when it
	// was last answered so.
	Since string
	Delta [][]byte
}

// Page is one page of a snapshot: stored entries oldest first, what nobody could
// record and, where more follow, the cursor of the next page. Where Since is
// set, Entries are not the log but what the reader of that revision lacks of
// it, in its order: `[from,count]` for a run of the entries it holds that
// stand, and every other entry itself. Unchanged answers a reader that already
// holds the revision.
type Page struct {
	Revision   string
	Names      string
	Unchanged  bool
	Since      string
	Entries    [][]byte
	Next       string
	Counters   []byte
	Corrupt    int64
	Incomplete bool
}

// Written is each row as it is sent: the very bytes last holds where the row
// reads as it did.
func Written(rows []Entry, last Held) [][]byte {
	out := make([][]byte, len(rows))
	// The row after the one found last is looked at first: most stand in order.
	next := 0
	var places map[string]int
	for n, row := range rows {
		at, found := next, next < len(last.Rows) && last.Rows[next].ID == row.ID
		if !found && len(last.Rows) > 0 {
			if places == nil {
				places = make(map[string]int, len(last.Rows))
				for place, was := range last.Rows {
					places[was.ID] = place
				}
			}
			at, found = places[row.ID]
		}
		if !found {
			out[n] = fields.Marshal(row)
			continue
		}
		next = at + 1
		// Equal in every field and pointer: a segment served from memory.
		if last.Rows[at] == row {
			out[n] = last.Entries[at]
		} else if out[n] = fields.Marshal(row); bytes.Equal(out[n], last.Entries[at]) {
			out[n] = last.Entries[at]
		}
	}
	return out
}

// identical reports the very same bytes: an entry is never empty.
func identical(a, b []byte) bool {
	return &a[0] == &b[0]
}

// Alike reports that a reader of one read would be told nothing by the other.
func Alike(a, b Held) bool {
	return a.Corrupt == b.Corrupt && a.Incomplete == b.Incomplete && bytes.Equal(a.Counters, b.Counters) &&
		slices.EqualFunc(a.Entries, b.Entries, identical)
}

// Lacking is the entries of read as a reader of base lacks them, nil where that
// is no shorter than the entries themselves.
func Lacking(base, read Held) [][]byte {
	places := make(map[*byte]int, len(base.Entries))
	for place, entry := range base.Entries {
		places[&entry[0]] = place
	}
	out := [][]byte{}
	from, count := 0, 0
	flush := func() {
		if count > 0 {
			out = append(out, []byte("["+strconv.Itoa(from)+","+strconv.Itoa(count)+"]"))
			count = 0
		}
	}
	for _, entry := range read.Entries {
		place, stands := places[&entry[0]]
		switch {
		case !stands:
			flush()
			out = append(out, entry)
		case count > 0 && place == from+count:
			count++
		default:
			flush()
			from, count = place, 1
		}
	}
	flush()
	if len(out) >= len(read.Entries) {
		return nil
	}
	return out
}

// pageRoom is what a page's entries leave for the rest of its answer.
const pageRoom = PageBytes - 8192

// sent is what one entry costs on the pipe: the answer is encoded again there,
// which writes each of these characters as six bytes, and a separator follows.
func sent(entry []byte) int {
	size := len(entry) + 1
	for _, character := range []string{"<", ">", "&"} {
		size += 5 * bytes.Count(entry, []byte(character))
	}
	for _, separator := range []string{"\u2028", "\u2029"} {
		size += 3 * bytes.Count(entry, []byte(separator))
	}
	return size
}

// Page is the part of read at offset: of its entries, or of its delta where the
// reader holds since.
func (read Held) Page(since string, offset int) *Page {
	entries := read.Entries
	if since != "" {
		entries = read.Delta
	}
	result := &Page{
		Revision:   read.Revision,
		Names:      read.Names,
		Since:      since,
		Counters:   read.Counters,
		Corrupt:    read.Corrupt,
		Incomplete: read.Incomplete,
	}
	size, end := 0, offset
	for end < len(entries) && (end == offset || size+sent(entries[end]) <= pageRoom) {
		size += sent(entries[end])
		end++
	}
	result.Entries = entries[offset:end]
	if end < len(entries) {
		result.Next = read.Revision + ":" + strconv.Itoa(end) + ":" + since
	}
	return result
}

// Further is the page that cursor names of one of the held reads; false where
// none of them holds it any more.
func Further(reads []Held, cursor string) (*Page, bool) {
	of, rest, _ := strings.Cut(cursor, ":")
	at, since, _ := strings.Cut(rest, ":")
	offset, err := strconv.Atoi(at)
	for _, read := range reads {
		of, size := read.Revision == of, len(read.Entries)
		if since != "" {
			of, size = of && read.Since == since, len(read.Delta)
		}
		if of && err == nil && offset > 0 && offset < size {
			return read.Page(since, offset), true
		}
	}
	return nil, false
}
