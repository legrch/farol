package git

import "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"

// Client measures project folders and reads their Git metadata without running Git.
type Client struct{}

var _ client.CodexFolders = Client{}
var _ client.Revisions = Client{}
