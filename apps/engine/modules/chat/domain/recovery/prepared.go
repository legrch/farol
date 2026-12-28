package recovery

// A prepared empty recovery's selection is judged in two steps, so that the
// profile is asked about only for a selection whose identifiers passed.

// PreparedNamed reports whether the selection is spelled: a canonical operation
// identifier and wire identifiers.
func PreparedNamed(in PreparedEmptyInput, validID func(string) bool) bool {
	o, s := in.Original, in.Original.Selection
	b := s.Current
	if !OperationID(s.OperationID) {
		return false
	}
	for _, id := range []string{o.OwnerID, o.ComputerID, b.ProfileID, b.BackendGeneration, b.BuildID, b.HostLifetimeID, b.ChildLaunchID, s.Next.ProfileID, s.Next.BackendGeneration, s.BuildID, s.HostLifetimeID, s.ChildLaunchID} {
		if !validID(id) {
			return false
		}
	}
	return true
}

// PreparedPinned reports whether the selection is consistent: a valid profile,
// the pinned intent and steps, two selected mutations, and a successor that is
// not the original.
func PreparedPinned(in PreparedEmptyInput, validProfile bool) bool {
	o, s := in.Original, in.Original.Selection
	b := s.Current
	return validProfile && in.PendingSHA != ([32]byte{}) && in.OriginalSteps >= 1 && in.OriginalSteps <= 1024 && len(o.Mutations) == 2 && o.AccessDigest != ([32]byte{}) && s.HeadDigest != ([32]byte{}) && s.LifecycleDigest != ([32]byte{}) && b.ProfileID == o.Profile.ProfileID && b.ParentRoot.Device == o.Profile.Device && b.ParentRoot.Inode == o.Profile.Inode && b.ChatRoot.Device == b.ParentRoot.Device && b.ChatRoot.Inode != 0 && b.ChatRoot != b.ParentRoot && b.ChatRoot.OwnerUID == b.ParentRoot.OwnerUID && s.Next.ProfileID == b.ProfileID && s.Next.BackendGeneration != b.BackendGeneration && s.HostLifetimeID != b.HostLifetimeID && s.ChildLaunchID != b.ChildLaunchID
}
