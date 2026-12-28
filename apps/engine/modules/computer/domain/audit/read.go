package audit

// Read is the operations directory read once: every readable entry of the
// window in file order, and what other writers could not record.
type Read struct {
	Entries  []Entry
	Counters Counters
	Corrupt  int64
	// Incomplete means a current segment could not be read to its end.
	Incomplete bool
	// Undamaged names, where lines cannot be read, the entries written after
	// the last of them: nothing written later about one of these is in such a
	// line.
	Undamaged map[string]bool
	// Until is the time from which the same files read differently, because
	// something in them ages out. Zero where this read stands for no later one:
	// a file did not open, or an append may be in flight.
	Until int64
}
