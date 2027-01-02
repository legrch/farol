package git

import clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"

// Client measures project folders and reads their Git metadata without running Git.
type Client struct{}

var _ clientport.CodexFolders = Client{}
var _ clientport.Revisions = Client{}
