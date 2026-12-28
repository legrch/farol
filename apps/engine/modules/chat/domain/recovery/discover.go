package recovery

// Discoverable reports whether a discovery selection may be observed: a valid
// Dev profile, the running build, wire identifiers, a scope generation and
// digests left empty for the discovery to supply, and a bounded mutation
// selection. validProfile is asked for before the call.
func Discoverable(in PreservedRecoveryInput, validProfile bool, validID func(string) bool, buildID string) bool {
	v, c := validID, in.Selection
	return validProfile && DevRoot(in.Profile.Root) && v(in.OwnerID) && v(in.ComputerID) &&
		c.BuildID == buildID && v(c.OperationID) && v(c.HostLifetimeID) && v(c.ChildLaunchID) &&
		c.Current.Scope.ProfileID == in.Profile.ProfileID && c.Current.Scope.BackendGeneration == "" &&
		c.Next.ProfileID == in.Profile.ProfileID && v(c.Next.BackendGeneration) &&
		c.HandoffDigest == ([32]byte{}) && c.LifecycleDigest == ([32]byte{}) && c.ResultsDigest == ([32]byte{}) &&
		in.AccessDigest != ([32]byte{}) && len(in.Mutations) <= PreservedMutations
}
