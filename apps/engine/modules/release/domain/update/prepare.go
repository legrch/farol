package update

const localUnavailable = "UPDATE_LOCAL_IMPORT_UNAVAILABLE"

// prepareLocal imports the archive the composition selected. Replacing needs
// the exact admitted build; without it only an idle updater imports.
func (t *turn) prepareLocal(ticket ticket, replacing bool, buildID string) {
	if replacing {
		if !t.initialized || t.lane.busy || t.closing() || t.view.Phase != Ready || t.view.BlockedBy != "" ||
			!t.retained || t.ready.BuildID != buildID || t.ready.Version != t.view.Version {
			t.done(ticket)
			return
		}
	} else if !t.canPrepare() || t.view.Phase != Idle {
		t.done(ticket)
		return
	}
	previous := t.view
	if !t.ports.PrepareLocal {
		t.begin(showing, ticket)
		view := previous
		if replacing {
			view.BlockedBy = localUnavailable
		} else {
			view = failedView(localUnavailable, false)
		}
		t.present(view, handled)
		return
	}
	t.begin(importing, ticket)
	t.lane.previous, t.lane.replacing, t.lane.original = previous, replacing, t.ready
	t.present(View{Phase: Downloading}, announced)
}

// Repeats reports whether a proposed local replacement reuses any identity
// of the original offer. Both the reducer and the final publisher require a
// distinct selection. A new path alone does not make an archive new.
func (prepared Package) Repeats(original Package) bool {
	return prepared.BuildID == original.BuildID || prepared.Handle == original.Handle ||
		prepared.ArchiveSHA256 == original.ArchiveSHA256 || prepared.ArtifactSHA256 == original.ArtifactSHA256
}

func (t *turn) imported(answer Answer) {
	switch value := answer.(type) {
	case Staged:
		// The producer may have staged an intent, but has not selected a new
		// package. Both archives stay with their owner for reconciliation.
		if t.lane.replacing && value.Package.Repeats(t.lane.original) {
			t.present(failedView("UPDATE_LOCAL_CANDIDATE_NOT_NEW", true), published)
			return
		}
		t.retain(value.Package)
	case Refused:
		t.refuseStaging(value)
	default:
		t.thrown()
	}
}
