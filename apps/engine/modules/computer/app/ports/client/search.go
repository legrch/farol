package client

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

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
	Unshown                    folder.Unshown
}
