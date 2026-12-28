package store

type SearchRequest struct {
	Workspace             Descriptor
	RelativePath, Pattern string
}

type SearchMatch struct {
	Path      string
	Line      uint64
	Text      string
	Truncated bool
}

type SearchResponse struct {
	// Binding is observed by the native boundary, not copied from policy alone.
	Binding                    *DirectoryBinding
	Matches                    []SearchMatch
	ResultLimited, ScanLimited bool
	Unshown                    Unshown
}
