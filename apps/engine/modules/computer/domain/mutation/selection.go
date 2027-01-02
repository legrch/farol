package mutation

// Owner is selected by the authenticated profile composition. Stable
// operation identity survives a connector lifetime; it confers no authority.
type Owner struct {
	OperationID string
	OwnerID     string
	ProfileID   string
	ComputerID  string
}

// Selection is the owner of one connector mutation, the Computer generation it
// is made under and the original execution it comes from.
type Selection struct {
	Owner
	ComputerGeneration uint64
	Origin             ConnectorOrigin
}

// Identity is the stable identity of a connector's operation.
func (s Owner) Identity() Identity {
	return Identity{
		Scope:       ScopeConnector,
		OperationID: s.OperationID,
		OwnerID:     s.OwnerID,
		ProfileID:   s.ProfileID,
		ComputerID:  s.ComputerID,
	}
}

// Valid reports that every identifier is one.
func (s Owner) Valid() bool {
	return Identifier(s.OperationID, 160) && Identifier(s.OwnerID, 80) &&
		Identifier(s.ProfileID, 160) && Identifier(s.ComputerID, 120)
}

// SettingsSelection is supplied by the trusted composition, not selected by a
// renderer body. Generation binds the admitted attempt; it is never a new key.
// ProfileID isolates the durable owner operation from other application profiles.
type SettingsSelection struct {
	OperationID        string
	OwnerID            string
	ProfileID          string
	ComputerID         string
	ComputerGeneration uint64
}

// Identity is the stable identity of the owner's operation.
func (s SettingsSelection) Identity() Identity {
	return Identity{
		Scope:       ScopeOwnerSettings,
		OperationID: s.OperationID,
		OwnerID:     s.OwnerID,
		ProfileID:   s.ProfileID,
		ComputerID:  s.ComputerID,
	}
}

// Valid reports that every identifier is one and the generation a safe integer.
func (s SettingsSelection) Valid() bool {
	return Identifier(s.OperationID, 160) && Identifier(s.OwnerID, 80) &&
		Identifier(s.ProfileID, 160) && Identifier(s.ComputerID, 120) && s.ComputerGeneration <= MaxSafeInteger
}
