package client

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type SearchRequest struct {
	Workspace             Descriptor
	RelativePath, Pattern string
}

type SearchResponse struct {
	// Binding is observed by the native boundary, not copied from policy alone.
	Binding                    *DirectoryBinding
	Matches                    []workspace.Match
	ResultLimited, ScanLimited bool
	Unshown                    folder.Unshown
}
