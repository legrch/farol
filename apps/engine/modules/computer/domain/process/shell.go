package process

// ShellInput is the request input of one connector shell command inside an
// existing workspace. It never selects an executable, environment, root,
// deadline, authority or native qualification.
type ShellInput struct {
	KeepStdinOpen                            bool
	WorkspaceID, RelativeCwd, Command, Stdin string
	Write                                    bool
}
