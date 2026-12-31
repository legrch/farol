package repo

// Config addresses only the Codex profile chosen at launch.
type Config interface {
	// Read pins the selected directory until Close.
	Read() (ConfigFile, error)
	Close()
	Save(SaveParams) error
	Sweep() error
	Backups(func(string) (string, error)) error
}

type SaveParams struct {
	// Before is what Read answered; a file changed since then is not written.
	Before ConfigFile
	Text   string
}

type ConfigFile struct {
	Text    string
	Version string
}
