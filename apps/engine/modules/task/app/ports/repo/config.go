package repo

// Config addresses only the Codex profile chosen at launch.
type Config interface {
	// Read pins the selected directory until Close.
	Read() (ConfigFile, error)
	Close()
	Save(ConfigFile, string) error
	Sweep() error
	Backups(func(string) (string, error)) error
}

type ConfigFile struct {
	Text    string
	Version string
}
