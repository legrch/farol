package publication

// Controls is one measurement of an executable. One that proves
// neither control still says that this file was asked.
type Controls struct {
	ExecutableSHA256   string
	Message, Interrupt *Control
	// MessageLacking says that this executable lacks what a message needs.
	MessageLacking bool
}

// Control is the independent schema witness of one further
// control, measured by this run of the desktop and saved nowhere.
type Control struct {
	Kind, Protocol, BaseSchemaSHA256, SchemaSHA256 string
}
