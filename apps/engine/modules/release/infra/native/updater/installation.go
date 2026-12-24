package updater

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/store"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	executionnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/execution"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/journal"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/rejection"
	"time"
)

// Installation composes the existing journal, rejection and installation
// runtime owners over borrowed routes (client.UpdaterInstallation). It holds no
// state and never calls the Milestone itself.
type Installation struct{}

var _ client.UpdaterInstallation = Installation{}

// Observe is the bounded journal observation and the read-only installation
// projection. Neither scope executes or repairs anything.
func (Installation) Observe(ctx context.Context, o client.UpdaterObservation, fn func(client.HelperInstallationObservation) error) error {
	borrowed, err := files(o.Files)
	if err != nil {
		return err
	}
	return journal.WithObservation(ctx, o.Directory, borrowed.Operation, o.Binding, o.Operation, o.Admission, func(reader *journal.Observation) error {
		return executionnative.WithObservation(ctx, executionnative.ObservationConfig{
			Request: o.Request, Files: borrowed, Journal: reader, Until: o.Until,
			Reverify: o.Reverify, Unknown: o.Unknown, RetainUnknown: o.RetainUnknown,
		}, fn)
	})
}

// OpenJournal opens the existing operation journal under one admission.
func (Installation) OpenJournal(ctx context.Context, directory string, operation release.Operation, admission repo.JournalAdmission) (repo.UpdaterJournal, error) {
	repository, err := journal.New(ctx, directory, operation, admission)
	if err != nil {
		return nil, err
	}
	return repository, nil
}

// OpenRejection opens the target rejection record over the borrowed operation
// directory with the same admission.
func (Installation) OpenRejection(ctx context.Context, f client.UpdaterFiles, binding release.JournalDirectory, operation release.Operation, admission repo.JournalAdmission, until time.Time) (store.UpdaterRejection, error) {
	borrowed, err := files(f)
	if err != nil {
		return nil, err
	}
	rejected, err := rejection.New(ctx, borrowed.Operation, binding, operation, admission, until)
	if err != nil {
		return nil, err
	}
	return rejected, nil
}

// Reopen launches the build an abandoned helper left installed.
func (Installation) Reopen(ctx context.Context, c client.UpdaterConfig, build release.HelperBuild) error {
	borrowed, err := files(c.Files)
	if err != nil {
		return err
	}
	return executionnative.Reopen(ctx, executionnative.Config{
		PhaseLog: c.PhaseLog, Request: c.Request, Files: borrowed, Until: c.Until,
		Reverify: c.Reverify, Unknown: c.Unknown, RetainUnknown: c.RetainUnknown,
		RelaunchArguments: c.RelaunchArguments, MeasureSelf: c.MeasureSelf,
	}, build)
}

// Install exposes the admitted installation runtime for one execution.
func (Installation) Install(ctx context.Context, c client.UpdaterConfig, fn func(client.UpdaterRuntime) error) error {
	borrowed, err := files(c.Files)
	if err != nil {
		return err
	}
	config := executionnative.Config{
		QuitNote: c.QuitNote, PhaseLog: c.PhaseLog,
		Request: c.Request, Files: borrowed, Journal: c.Journal, Rejection: c.Rejection, Until: c.Until,
		Reverify: c.Reverify, Unknown: c.Unknown, RetainUnknown: c.RetainUnknown,
		RelaunchArguments: c.RelaunchArguments, MeasureSelf: c.MeasureSelf,
	}
	return executionnative.WithAdmittedInstallation(ctx, config, func(native executionnative.AdmittedInstallation) error {
		return fn(native)
	})
}
