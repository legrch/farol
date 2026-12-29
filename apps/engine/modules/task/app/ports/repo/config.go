package repo

// Config addresses only the Codex profile chosen at launch.
type Config interface {
	Read() (ConfigFile, error)
	Save(ConfigFile, string) error
	Sweep() error
	Backups(func(string) string) error
}

type ConfigFile struct {
	Text    string
	Version string
}
