package codex

// RuntimeCatalogue is an observation, never policy or execution authority.
// Status is ready or unavailable; only fields belonging to that state are set.
type RuntimeCatalogue struct {
	Status     string
	Source     string
	Scope      string
	ObservedAt int64
	Models     []RuntimeModel
	Code       string
}

type RuntimeModel struct {
	ID               string
	Model            string
	DisplayName      string
	Hidden           bool
	SupportedEfforts []string
	DefaultEffort    *string
}
