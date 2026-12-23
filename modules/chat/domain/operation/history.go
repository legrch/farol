package operation

// The history of deep-test attempts is kept so that none is run twice, and every
// reader of it refuses one that is past these bounds.
const (
	// RecordBytes is what a reader of one record reads at most.
	RecordBytes = 64 << 10
	// HistoryRecords and HistoryBytes bound the whole history.
	HistoryRecords = 16384
	HistoryBytes   = 32 << 20
	// outstanding bounds the attempts that are not acknowledged.
	outstanding = 256
)

// History is every deep-test attempt and the size of their files.
type History struct {
	Records []Record
	Bytes   int64
}

// Room reports that one more attempt keeps the history readable, also when every
// attempt that can be outstanding grows to the largest record.
func (h History) Room() bool {
	open := 0
	for _, record := range h.Records {
		if record.Phase != Acknowledged {
			open++
		}
	}
	return len(h.Records) < HistoryRecords && h.Bytes+RecordBytes*(outstanding+1) <= HistoryBytes && open < outstanding
}
