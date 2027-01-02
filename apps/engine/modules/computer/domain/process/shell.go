package process

import "github.com/legrch/farol/apps/engine/modules/computer/domain/identity"

// ShellInput is the request input of one connector shell command inside an
// existing workspace. It never selects an executable, environment, root,
// deadline, authority or native qualification.
type ShellInput struct {
	// Client is set by the service from its slot, never by a request.
	Client                                   identity.Client
	KeepStdinOpen                            bool
	WorkspaceID, RelativeCwd, Command, Stdin string
	Write                                    bool
}
