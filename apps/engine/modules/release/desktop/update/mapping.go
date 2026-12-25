package update

import (
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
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

func decimal(number int64) *string {
	text := envelope.Decimal(uint64(number))
	return &text
}

func ports(p wire.ReleaseUpdatePorts) rules.Ports {
	return rules.Ports{
		ReadAutomatic: p.ReadAutomatic, WriteAutomatic: p.WriteAutomatic, ReadOnQuit: p.ReadOnQuit,
		WriteOnQuit: p.WriteOnQuit, Notice: p.Notice, NoticeSeen: p.NoticeSeen,
		FailureResolved: p.FailureResolved, PrepareLocal: p.PrepareLocal, ApplyOnQuit: p.ApplyOnQuit,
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

func packaged(p rules.Package) *wire.ReleaseUpdatePackage {
	return &wire.ReleaseUpdatePackage{
		Handle: p.Handle, Version: p.Version, BuildId: p.BuildID,
		ArchiveSha256: p.ArchiveSHA256, ArtifactSha256: p.ArtifactSHA256, Notes: optional(p.Notes),
	}
}

func preference(p rules.Preference) wire.ReleaseUpdatePreference {
	return wire.ReleaseUpdatePreference{
		Status: string(p.Status), Enabled: p.Enabled, Scope: optional(string(p.Scope)), Code: optional(p.Code),
	}
}

// view carries for each phase the fields of the desktop's public view. A field
// that view writes as null is left out.
func view(v rules.View) wire.ReleaseUpdateView {
	out := wire.ReleaseUpdateView{Phase: string(v.Phase)}
	switch v.Phase {
	case rules.Idle:
		if v.Checked {
			out.CheckedAt = decimal(v.CheckedAt)
		}
		out.RollbackVersion, out.BlockedBy = optional(v.RollbackVersion), optional(v.BlockedBy)
	case rules.Recovery:
		out.Version, out.BlockedBy = &v.Version, optional(v.BlockedBy)
	case rules.Downloading:
		if v.Progress.Stage != "" {
			progress := wire.ReleaseUpdateTransfer{Stage: string(v.Progress.Stage)}
			if v.Progress.Stage == rules.Transferring {
				progress.ReceivedBytes, progress.TotalBytes = decimal(v.Progress.ReceivedBytes), decimal(v.Progress.TotalBytes)
			}
			out.Progress = &progress
		}
	case rules.Available, rules.Ready:
		out.Version, out.Deferred, out.Notes = &v.Version, &v.Deferred, optional(v.Notes)
		if v.Phase == rules.Ready {
			out.BlockedBy = optional(v.BlockedBy)
			if v.InstallsByItself {
				out.InstallsByItself = &v.InstallsByItself
			}
		}
	case rules.Applying:
		out.Version = &v.Version
	case rules.Failed:
		out.Code, out.RecoveryRequired, out.RollbackVersion = &v.Code, &v.RecoveryRequired, optional(v.RollbackVersion)
		if v.RetryAt != 0 {
			out.RetryAt = decimal(v.RetryAt)
		}
	}
	if v.Noticed {
		out.Notice = &wire.ReleaseUpdateNotice{Key: v.Notice.Key, Seen: v.Notice.Seen, BlockedBy: optional(v.Notice.BlockedBy)}
	}
	if v.Automatic.Status != "" {
		held := preference(v.Automatic)
		out.AutomaticUpdatePreference = &held
	}
	if v.OnQuit.Status != "" {
		held := preference(v.OnQuit)
		out.InstallOnQuitPreference = &held
	}
	return out
}

// outgoing is one effect with the arguments of its kind only.
func outgoing(e rules.Effect) wire.ReleaseUpdateEffect {
	out := wire.ReleaseUpdateEffect{Kind: string(e.Kind)}
	if e.ID != 0 {
		id := envelope.Decimal(e.ID)
		out.Effect = &id
	}
	shown := func() {
		current := view(e.View)
		out.View = &current
	}
	switch e.Kind {
	case rules.Publish:
		shown()
	case rules.DescribeNotice:
		shown()
		out.Reuse = &e.Reuse
		if e.Versioned {
			out.Version = &e.Version
		}
	case rules.Retain:
		out.Package = packaged(e.Package)
	case rules.Apply:
		out.Package, out.ConfirmedVersion = packaged(e.Package), optional(e.Confirmed)
	case rules.ApplyQuitting:
		out.Package, out.DeadlineAt = packaged(e.Package), decimal(e.DeadlineAt)
	case rules.SkipBuild, rules.DeferBuild:
		out.BuildId = &e.BuildID
	case rules.RestorePrevious:
		action := string(e.Action)
		out.Action = &action
	case rules.MarkSeen:
		out.Key = &e.Key
	case rules.WriteAutomatic:
		out.Enabled, out.Scope = &e.Enabled, optional(string(e.Scope))
	case rules.WriteQuitPreference:
		out.Enabled = &e.Enabled
	}
	return out
}

func receipt(r rules.Receipt) wire.ReleaseUpdateReceipt {
	return wire.ReleaseUpdateReceipt{Status: string(r.Status), Code: optional(r.Code)}
}

func quitState(q rules.QuitState) wire.ReleaseUpdateQuitState {
	out := wire.ReleaseUpdateQuitState{Status: string(q.Status)}
	if q.Status != rules.QuitIdle {
		out.DeadlineAt = decimal(q.DeadlineAt)
	}
	if q.Status == rules.QuitSettled {
		settled := receipt(q.Receipt)
		out.Receipt = &settled
	}
	return out
}
