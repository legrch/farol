package updater

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/release/app/port"
	release "github.com/legrch/farol/modules/release/domain"
	executionnative "github.com/legrch/farol/modules/release/infra/native/execution"
	"github.com/legrch/farol/modules/release/infra/repos/journal"
	"github.com/legrch/farol/modules/release/infra/repos/rejection"
)

// Installation composes the existing journal, rejection and installation
// runtime owners over borrowed routes (port.UpdaterInstallation). It holds no
// state and never calls the Milestone itself.
type Installation struct{}

var _ port.UpdaterInstallation = Installation{}

// Observe is the bounded journal observation and the read-only installation
// projection. Neither scope executes or repairs anything.
func (Installation) Observe(ctx context.Context, o port.UpdaterObservation, fn func(port.HelperInstallationObservation) error) error {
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
func (Installation) OpenJournal(ctx context.Context, directory string, operation release.Operation, admission port.JournalAdmission) (port.UpdaterJournal, error) {
	repository, err := journal.New(ctx, directory, operation, admission)
	if err != nil {
		return nil, err
	}
	return repository, nil
}

// OpenRejection opens the target rejection record over the borrowed operation
// directory with the same admission.
func (Installation) OpenRejection(ctx context.Context, f port.UpdaterFiles, binding release.JournalDirectory, operation release.Operation, admission port.JournalAdmission, until time.Time) (port.UpdaterRejection, error) {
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

// Install exposes the admitted installation runtime for one execution.
func (Installation) Install(ctx context.Context, c port.UpdaterConfig, fn func(port.UpdaterRuntime) error) error {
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
