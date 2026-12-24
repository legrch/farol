package filesystem

const (
	searchFileBytes  = 8 * 1024 * 1024
	searchTotalBytes = 64 * 1024 * 1024
	// searchPlaces is how many searches of one engine run at once. Each holds
	// one file of up to searchFileBytes in memory, so together they hold what
	// one search may read in all.
	searchPlaces      = searchTotalBytes / searchFileBytes
	searchOutputBytes = 512*1024 - 1024
	searchEntries     = 100000
	searchDirectories = 10000
	searchDepth       = 64
	searchMatches     = 100
	searchLineRunes   = 500
	searchIgnoreBytes = 256 * 1024
	searchIgnoreRules = 4096
)
