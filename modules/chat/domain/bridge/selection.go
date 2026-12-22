package bridge

type Selection struct {
	Provider, Alias, AccountID, ModelID, Effort, Mode string
	ToolsEnabled                                      bool
	ConnectorID, ConnectorGrantID                     string
}

type Resolution struct {
	RequestedAlias, RequestedExecutor, RequestedEffort, RequestedMode string
	Resolved                                                          Selection
	ConfigSHA256, TranslationID                                       string
}

type Target struct {
	Required                                            RequiredControls
	Mode                                                string
	ConversationID, PreviousUserTurnID, PreviousReplyID string
	Selection                                           Selection
	Resolution                                          Resolution
}

type ControlFact struct{ Value, Literal, Source string }

type SelectionFacts struct {
	Model, Effort, Mode, Connector ControlFact
	ObservedAtMillis               uint64
}

type RequiredControls struct{ Model, Effort, Mode, Connector bool }
