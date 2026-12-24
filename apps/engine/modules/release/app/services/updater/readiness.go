package updater

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// journalObservation is the ONE implementer of
// HelperJournalObservationAdmission. It borrows the preflight scope: custody
// proof is the scope's own Check, uncertainty is its sticky retained state,
// and the gate is private to this observation. It is not a JournalAdmission:
// it proves no stopped writer or exclusion and creates no default reader,
// writer, CAS or repair authority. A nil or ended scope refuses.
type journalObservation struct {
	helper    helper
	gate      release.StateGate
	operation release.Operation
	binding   release.JournalDirectory
}

var _ repo.HelperJournalObservationAdmission = (*journalObservation)(nil)

func (a *journalObservation) JournalGate() release.StateGate {
	if a == nil || a.helper.state == nil {
		return nil
	}
	return a.gate
}

// ReverifyHelperJournalObservation never reenters the gate; the preflight
// scope's Check takes only the native gate. begin refuses an ended scope or
// one with retained uncertainty.
func (a *journalObservation) ReverifyHelperJournalObservation(ctx context.Context, op release.Operation, binding release.JournalDirectory) error {
	if a == nil || a.helper.state == nil || ctx == nil || op != a.operation || binding != a.binding {
		return release.JournalUnproven
	}
	return a.helper.reverify(ctx, a.helper.state.request)
}

func (a *journalObservation) JournalUnknown(op release.Operation) bool {
	return a == nil || a.helper.state == nil || op != a.operation || a.helper.unknown() != nil
}

func (a *journalObservation) RetainJournalUnknown(release.Operation) {
	if a != nil {
		a.helper.retainUnknown(nil)
	}
}

// operationOf derives the full operation and the fixed operation path from
// the parsed request. The routes pin the update directory and the operation
// directory beneath it; their identities are the journal's expected binding.
func operationOf(request release.HelperRequest) (release.Operation, string) {
	build := func(b release.HelperBuild) release.Build {
		return release.Build{Digest: b.Digest, Version: b.Version, BuildID: b.BuildID}
	}
	operation := release.Operation{ID: request.OperationID, Source: build(request.Source), Target: build(request.Target)}
	directory := request.Home + "/Library/Application Support/io.github.legrch.farol/installed-updates/" + request.OperationID
	return operation, directory
}

// bindingOf is the borrowed operation directory's binding; ok is false when
// none is borrowed.
func bindingOf(files client.UpdaterFiles) (release.JournalDirectory, bool) {
	if files == nil {
		return release.JournalDirectory{}, false
	}
	return files.Binding()
}

// ready is the production readiness seam. It composes only the existing
// owners over the borrowed files: bounded journal observation, the read-only
// installation projection and the Milestone's pure policy. It never calls
// Execute, so no journal, app, install, recovery or relaunch effect occurs.
func (s *Service) ready(ctx context.Context, milestone capability.UpdaterMilestone, h helper) (ready capability.UpdaterReadiness, err error) {
	o := h.state
	if ctx == nil || milestone == nil || o == nil {
		return nil, fail(false)
	}
	binding, ok := bindingOf(o.files)
	if !ok {
		return nil, fail(false)
	}
	request := requestCopy(o.request)
	operation, directory := operationOf(request)
	admission := &journalObservation{helper: h, gate: s.dependencies.Gates.Gate(), operation: operation, binding: binding}
	// The observation scopes re-wrap every callback error as an internal,
	// uncertain scope failure, which would erase a clean application refusal.
	// Record it at the site instead and let the read-only scopes settle
	// normally. Observation retains nothing and has no effect, so a refusal
	// here is only recorded when no uncertainty was retained before it.
	var refusal *refusalRecord
	err = s.dependencies.Installation.Observe(ctx, client.UpdaterObservation{
		Directory: directory, Files: o.files, Binding: binding, Operation: operation, Admission: admission,
		Request: request, Until: o.until, Reverify: h.reverify, Unknown: h.unknown, RetainUnknown: h.retainUnknown,
	}, func(observation client.HelperInstallationObservation) error {
		var e error
		ready, e = milestone.Inspect(ctx, observation)
		if e != nil && h.unknown() == nil {
			if phase, code, ok := refusalOf(e); ok {
				refusal, ready = &refusalRecord{phase: phase, code: code}, nil
				return nil
			}
		}
		return e
	})
	if err != nil {
		return nil, fail(false, err)
	}
	if refusal != nil {
		// Every scope returned normally. Sticky uncertainty still forbids it.
		if h.unknown() != nil || ready != nil {
			return nil, fail(true)
		}
		return nil, refusal
	}
	return ready, nil
}
