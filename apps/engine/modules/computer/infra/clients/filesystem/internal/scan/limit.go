package scan

import "time"

const (
	searchFileBytes  = 8 * 1024 * 1024
	searchTotalBytes = 64 * 1024 * 1024
	// Places is how many searches of one engine run at once. Each holds
	// one file of up to searchFileBytes in memory, so together they hold what
	// one search may read in all.
	Places = searchTotalBytes / searchFileBytes
	// SearchTime is how long one search scans, and Least the least of it
	// that a place is still worth taking for.
	SearchTime = 5 * time.Second
	Least      = time.Second
	// A line longer than searchLongLine is matched rune by rune, so that the
	// scan can stop inside it; it asks every searchCheckRunes runes whether to.
	searchLongLine    = 64 * 1024
	searchCheckRunes  = 4096
	searchOutputBytes = 512*1024 - 1024
	searchEntries     = 100000
	searchDirectories = 10000
	searchDepth       = 64
	searchMatches     = 100
	searchLineRunes   = 500
	searchIgnoreBytes = 256 * 1024
	searchIgnoreRules = 4096
)
