package ledger

// SettingsRead is how a Settings edit observation reads one record.
type SettingsRead uint8

const (
	// SettingsReadable: the record is the observed edit and has finished.
	SettingsReadable SettingsRead = iota
	// SettingsCrossed: the record is connector-scoped or another edit.
	SettingsCrossed
	// SettingsPending: the observed edit has not finished.
	SettingsPending
)

// ReadSettings judges one present record for the observation of edit want.
func ReadSettings(e Entry, want Edit) SettingsRead {
	switch {
	case e.Edit == nil || *e.Edit != want:
		return SettingsCrossed
	case e.Phase == Pending:
		return SettingsPending
	default:
		return SettingsReadable
	}
}

// SettingsEdit is a record's Settings edit identity. A connector-scoped
// record has none, so no Settings read ever matches it.
func SettingsEdit(connector bool, workspace, path string, generation uint64) *Edit {
	if connector {
		return nil
	}
	return &Edit{
		Workspace:  workspace,
		Path:       path,
		Generation: generation,
	}
}
