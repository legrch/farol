package repo

// Config addresses only the Codex profile chosen at launch.
type Config interface {
	// ReadConfig pins the selected directory until Close.
	ReadConfig() (ConfigFile, error)
	Close()
	SaveConfig(SaveConfigParams) error
	SweepConfig() error
	CleanBackups(func(string) (string, error)) error
}

type SaveConfigParams struct {
	// Before is what Read answered; a file changed since then is not written.
	Before ConfigFile
	Text   string
}

type ConfigFile struct {
	Text    string
	Version string
}
