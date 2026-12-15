package recovery

// Admission is the closed-recovery mode of one owner selection.
type Admission struct {
	InstalledPreserved, InstalledEmpty, UnacknowledgedDev bool
	Interrupted, ColdRestart                              bool
	Mutations, Preserved                                  int
	// DevRoot and InstalledRoot are the selected root's namespaces, each
	// already behind a valid profile path.
	DevRoot, InstalledRoot bool
}

// Admitted applies the mode matrix every empty recovery inspection and
// preparation applies before any IO: installed preserved and installed empty
// recovery need the installed root, no mutation selection and no Dev or
// interrupted mode; only installed preserved recovery carries preserved
// records or a cold-restart session; unacknowledged Dev recovery needs the Dev
// root and no interrupted selection.
func (a Admission) Admitted() bool {
	if a.InstalledPreserved && (a.InstalledEmpty || a.UnacknowledgedDev || a.Interrupted || !a.InstalledRoot || a.Mutations != 0 || a.Preserved == 0) {
		return false
	}
	if a.ColdRestart && !a.InstalledPreserved {
		return false
	}
	if !a.InstalledPreserved && a.Preserved != 0 {
		return false
	}
	if a.InstalledEmpty && (a.UnacknowledgedDev || a.Interrupted || !a.InstalledRoot || a.Mutations != 0) {
		return false
	}
	return !a.UnacknowledgedDev || !a.Interrupted && a.DevRoot
}

// Prepares reports whether the selection belongs to the preparation command
// that carries it: an installed selection only to the installed command, with
// exactly one installed mode and no Dev, interrupted or mutation selection.
func (a Admission) Prepares(installed bool) bool {
	if (a.InstalledEmpty || a.InstalledPreserved) != installed {
		return false
	}
	return !installed || !(a.InstalledEmpty && a.InstalledPreserved || a.UnacknowledgedDev || a.Interrupted || a.Mutations != 0)
}
