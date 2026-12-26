// Package install owns the install swap: the one bootstrap placement of a
// verified staged bundle into the empty /Applications/Farol.app slot. It never
// starts a GUI or repairs update records, and it never retries the move.
package install

import (
	"context"
	"encoding/hex"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"github.com/legrch/farol/apps/engine/modules/release/domain/publisher"
	"time"
)

// Timeout bounds one swap. The command creates it when it starts the swap.
const Timeout = 45 * time.Second

// WriteAheadTimeout bounds writing the staged tree to the disk before the swap
// starts. It is generous: the tree may be 1 GiB and nothing has moved yet.
const WriteAheadTimeout = 10 * time.Minute

// Dependencies are the swap's effects.
type Dependencies struct {
	Host      client.InstallHost
	Files     client.InstallFiles
	Profile   client.InstallProfile
	Processes client.InstallProcesses
	// Pin is the publisher of this build.
	Pin publisher.Pin
}

// Service runs the install swap.
type Service struct{ dependencies Dependencies }

// New returns the Service over its effects.
func New(dependencies Dependencies) *Service { return &Service{dependencies: dependencies} }

// SwapCommand names the staged bundle, its verified manifest, the slot and
// the private evidence directory that holds both.
type SwapCommand struct{ Staged, Manifest, Installed, Evidence string }

// SwapResult is a completed placement.
type SwapResult struct{}

// Swap makes one placement attempt. Every refusal before the durable pending
// record leaves nothing to recover. From that record on, a move whose outcome
// is not known to be no effect stays pending; only a known no-effect failure is
// recorded as refused. A pending record blocks a later attempt until that one
// holds the custody lock and sees the slot empty.
func (s *Service) Swap(ctx context.Context, cmd SwapCommand) (*SwapResult, error) {
	host, files := s.dependencies.Host, s.dependencies.Files
	if err := host.Platform(); err != nil {
		return nil, err
	}
	account, err := host.Account()
	if err != nil || account.Home == "" || cmd.Installed != installdomain.Slot {
		return nil, installdomain.New(installdomain.IdentityUnavailable)
	}
	// This is not an environment-selected backend. The executable must be the
	// target image that the script just validated and extracted.
	if err := host.TargetBackend(cmd.Evidence); err != nil {
		return nil, err
	}
	if err := files.PrivateDirectory(cmd.Evidence); err != nil {
		return nil, err
	}
	data, err := files.ReadManifest(cmd.Manifest)
	if err != nil {
		return nil, err
	}
	pin := s.dependencies.Pin
	m, err := installdomain.ParseManifest(data, pin)
	if err != nil {
		return nil, err
	}
	// Files.Signatures asks for a valid signature of anybody. Until it asks for the
	// pinned team, no signed release is placed, whatever is pinned.
	if m.TeamID != "" {
		return nil, installdomain.New(installdomain.SignatureInvalid)
	}
	placement, err := files.OpenPlacement(cmd.Evidence, cmd.Staged)
	if err != nil {
		return nil, err
	}
	defer placement.Close()
	stageID, err := placement.StageIdentity()
	if err != nil {
		return nil, err
	}
	appsID, err := placement.ApplicationsIdentity()
	if err != nil {
		return nil, err
	}
	if stageID.Device != appsID.Device {
		return nil, installdomain.New(installdomain.FilesystemMismatch)
	}
	if err = placement.VerifyStage(ctx, m); err != nil {
		return nil, installdomain.New(installdomain.StagedTreeInvalid)
	}
	if err = files.Signatures(ctx, cmd.Staged); err != nil {
		return nil, err
	}
	// A fixed custody location survives the per-invocation temporary directory.
	// An unresolved intent from a previous process blocks a new attempt while
	// anything is in the slot.
	custody, err := files.OpenCustody(account.Custody)
	if err != nil {
		return nil, err
	}
	defer custody.Close()
	previous, present, err := custody.Previous()
	if err != nil {
		return nil, err
	}
	empty := files.EmptySlot(cmd.Installed)
	if present {
		admit := installdomain.AdmitPrevious
		if empty == nil {
			admit = installdomain.AdmitOverEmptySlot
		}
		if err = admit(previous, pin); err != nil {
			return nil, err
		}
	}
	if empty != nil {
		return nil, empty
	}
	lease, err := s.dependencies.Profile.Acquire(account.Profile)
	if err != nil {
		return nil, err
	}
	if lease != nil {
		defer lease.Close()
	}
	profileState, err := s.dependencies.Profile.Inspect(ctx, account.Profile, cmd.Installed, m)
	if err != nil {
		return nil, err
	}
	if err := s.productionStopped(ctx); err != nil {
		return nil, err
	}
	parentID, err := placement.ParentIdentity()
	if err != nil {
		return nil, err
	}
	nonce, err := host.Nonce()
	if err != nil {
		return nil, installdomain.New(installdomain.CustodyUnavailable)
	}
	values, valid := installdomain.Values(m, pin)
	if !valid {
		return nil, installdomain.New(installdomain.ManifestInvalid)
	}
	if build, ok := files.StagedBuild(cmd.Staged); !ok || !installdomain.BuildMatches(build, values) {
		return nil, installdomain.New(installdomain.ManifestInvalid)
	}
	record := installdomain.Record{Schema: installdomain.Schema, ID: hex.EncodeToString(nonce[:]), Phase: installdomain.PhasePending, Version: m.Version, BuildID: m.BuildID, Digest: m.ArtifactSha256, Installed: cmd.Installed, Profile: account.Profile, Manifest: m.Raw}
	// Every refusal here precedes the namespace operation. The native adapter
	// may still promote pin-cleanup uncertainty after this return.
	fence := func(ctx context.Context) error {
		if lease != nil {
			if e := lease.Recheck(); e != nil {
				return e
			}
		}
		if e := s.productionStopped(ctx); e != nil {
			return e
		}
		if current, e := s.dependencies.Profile.Inspect(ctx, account.Profile, cmd.Installed, m); e != nil || current != profileState {
			return installdomain.New(installdomain.FreshStateUnconfirmed)
		}
		if e := placement.VerifyStage(ctx, m); e != nil {
			return installdomain.New(installdomain.StagedTreeChanged)
		}
		return files.EmptySlot(cmd.Installed)
	}
	until, _ := ctx.Deadline()
	move, err := placement.Prepare(parentID, stageID, appsID, until, fence)
	if err != nil {
		return nil, installdomain.New(installdomain.SwapUnavailable)
	}
	if err = write(custody, record); err != nil {
		return nil, err
	}
	// The intent is durable before the one namespace effect. Any unexpected
	// failure from this point remains pending and prohibits an automatic retry.
	if outcome, err := move.Run(ctx); err != nil {
		if installdomain.KnownNoEffect(outcome) {
			record.Phase = installdomain.PhaseRefused
			if e := write(custody, record); e != nil {
				return nil, installdomain.New(installdomain.RefusalRecordUnknown)
			}
		}
		return nil, fmt.Errorf("INSTALL_SWAP_OUTCOME_UNKNOWN_OR_REFUSED: %w", err)
	}
	if err = placement.VerifyInstalled(ctx, cmd.Installed, m); err != nil {
		return nil, installdomain.New(installdomain.ResultUnknown)
	}
	record.Phase = installdomain.PhaseCompleted
	if err = write(custody, record); err != nil {
		return nil, installdomain.New(installdomain.CompletionRecordUnknown)
	}
	return &SwapResult{}, nil
}

// productionStopped refuses a running production Farol. An unclassified Farol
// backend is a refusal; an unreadable inventory is unknown.
func (s *Service) productionStopped(ctx context.Context) error {
	processes := s.dependencies.Processes
	output, err := processes.List(ctx)
	if err != nil || len(output) == 0 || len(output) > 4*1024*1024 {
		return installdomain.New(installdomain.ProcessObservationUnknown)
	}
	return installdomain.Classify(string(output), s.dependencies.Host.PID(), func(pid int) (string, error) {
		return processes.Resolve(ctx, pid)
	})
}

func write(custody client.InstallCustody, record installdomain.Record) error {
	data, err := installdomain.Encode(record)
	if err != nil {
		return err
	}
	return custody.Write(record.ID, data)
}
