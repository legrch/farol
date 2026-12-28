package update

import (
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

// optional leaves out what a value does not have; value reads it back.
func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func count(number int64) *uint64 {
	positive := uint64(number)
	return &positive
}

func ports(p *releasev1.UpdatePorts) rules.Ports {
	return rules.Ports{
		ReadAutomatic: p.GetReadAutomatic(), WriteAutomatic: p.GetWriteAutomatic(), ReadOnQuit: p.GetReadOnQuit(),
		WriteOnQuit: p.GetWriteOnQuit(), Notice: p.GetNotice(), NoticeSeen: p.GetNoticeSeen(),
		FailureResolved: p.GetFailureResolved(), PrepareLocal: p.GetPrepareLocal(), ApplyOnQuit: p.GetApplyOnQuit(),
	}
}

// admitted is a verified package the desktop reports, whose closed shape has
// bounded its facts.
func admitted(p wire.ReleaseUpdatePackage) rules.Package {
	return rules.Package{
		Handle: p.Handle, Version: p.Version, BuildID: p.BuildId,
		ArchiveSHA256: p.ArchiveSha256, ArtifactSHA256: p.ArtifactSha256, Notes: value(p.Notes),
	}
}

func packaged(p rules.Package) *releasev1.UpdatePackage {
	return &releasev1.UpdatePackage{
		Handle: p.Handle, Version: p.Version, BuildId: p.BuildID,
		ArchiveSha256: p.ArchiveSHA256, ArtifactSha256: p.ArtifactSHA256, Notes: optional(p.Notes),
	}
}

func preference(p rules.Preference) *releasev1.UpdatePreference {
	return &releasev1.UpdatePreference{
		Status: string(p.Status), Enabled: p.Enabled, Scope: optional(string(p.Scope)), Code: optional(p.Code),
	}
}

// view carries for each phase the fields of the desktop's public view. A field
// that view writes as null is left out.
func view(v rules.View) *releasev1.UpdateView {
	out := &releasev1.UpdateView{Phase: string(v.Phase)}
	switch v.Phase {
	case rules.Idle:
		if v.Checked {
			out.CheckedAt = count(v.CheckedAt)
		}
		out.BlockedBy = optional(v.BlockedBy)
	case rules.Downloading:
		if v.Progress.Stage != "" {
			out.Progress = &releasev1.UpdateTransfer{Stage: string(v.Progress.Stage)}
			if v.Progress.Stage == rules.Transferring {
				out.Progress.ReceivedBytes, out.Progress.TotalBytes = count(v.Progress.ReceivedBytes), count(v.Progress.TotalBytes)
			}
		}
	case rules.Available, rules.Ready:
		out.Version, out.Deferred, out.Notes = &v.Version, &v.Deferred, optional(v.Notes)
		out.Offer = optional(v.Offer)
		if v.Phase == rules.Ready {
			out.BlockedBy = optional(v.BlockedBy)
			if v.InstallsByItself {
				out.InstallsByItself = &v.InstallsByItself
			}
		}
	case rules.Applying:
		out.Version = &v.Version
	case rules.Failed:
		out.Code, out.RecoveryRequired = &v.Code, &v.RecoveryRequired
		if v.RetryAt != 0 {
			out.RetryAt = count(v.RetryAt)
		}
	}
	if v.Noticed {
		out.Notice = &releasev1.UpdateNotice{Key: v.Notice.Key, Seen: v.Notice.Seen, BlockedBy: optional(v.Notice.BlockedBy)}
	}
	if v.Automatic.Status != "" {
		out.AutomaticUpdatePreference = preference(v.Automatic)
	}
	if v.OnQuit.Status != "" {
		out.InstallOnQuitPreference = preference(v.OnQuit)
	}
	return out
}

// outgoing is one effect with the arguments of its kind only.
func outgoing(e rules.Effect) *releasev1.UpdateEffect {
	out := &releasev1.UpdateEffect{Kind: string(e.Kind)}
	if e.ID != 0 {
		out.Effect = &e.ID
	}
	switch e.Kind {
	case rules.Publish:
		out.View = view(e.View)
	case rules.DescribeNotice:
		out.View = view(e.View)
		out.Reuse = &e.Reuse
		if e.Versioned {
			out.Version = &e.Version
		}
	case rules.Retain:
		out.Package = packaged(e.Package)
	case rules.Apply:
		out.Package, out.ConfirmedVersion = packaged(e.Package), optional(e.Confirmed)
	case rules.ApplyQuitting:
		out.Package, out.DeadlineAt = packaged(e.Package), count(e.DeadlineAt)
	case rules.Transfer, rules.SkipBuild, rules.DeferBuild:
		out.BuildId = &e.BuildID
	case rules.MarkSeen:
		out.Key = &e.Key
	case rules.WriteAutomatic:
		out.Enabled, out.Scope = &e.Enabled, optional(string(e.Scope))
	case rules.WriteQuitPreference:
		out.Enabled = &e.Enabled
	}
	return out
}

func receipt(r rules.Receipt) *releasev1.UpdateReceipt {
	return &releasev1.UpdateReceipt{Status: string(r.Status), Code: optional(r.Code)}
}

func quitState(q rules.QuitState) *releasev1.UpdateQuitState {
	out := &releasev1.UpdateQuitState{Status: string(q.Status)}
	if q.Status != rules.QuitIdle {
		out.DeadlineAt = count(q.DeadlineAt)
	}
	if q.Status == rules.QuitSettled {
		out.Receipt = receipt(q.Receipt)
	}
	return out
}
