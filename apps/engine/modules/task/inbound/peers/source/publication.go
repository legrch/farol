package source

// Facts is what a neighbour's publication says of the saved settings beside its
// approval: the facts themselves, the moment they were read at and what was
// measured of the Codex they name.
type Facts struct {
	Settings  []byte
	NowMillis int64
	// Controls is saved nowhere, nil where nothing was measured.
	Controls *Controls
}

// Controls is one measurement of the further controls of one Codex file.
type Controls struct {
	ExecutableSHA256 string
	Message          *Control
	Interrupt        *Control
	// MessageLacking says that this Codex lacks what a message needs.
	MessageLacking bool
}

// Control is the schema witness of one further control.
type Control struct {
	Kind             string
	Protocol         string
	BaseSchemaSHA256 string
	SchemaSHA256     string
}
