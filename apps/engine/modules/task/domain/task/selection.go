package task

type Selection struct {
	Provider                                   Provider
	ProjectID, WorkspaceID, ModelAlias, Effort string
}

// Matches compares the request, independent of later changes to installed models.
func (b Binding) Matches(s Selection) bool {
	return b.Provider == s.Provider && b.ProjectID == s.ProjectID && b.WorkspaceID == s.WorkspaceID &&
		b.ModelAlias == s.ModelAlias && b.Effort == s.Effort
}
