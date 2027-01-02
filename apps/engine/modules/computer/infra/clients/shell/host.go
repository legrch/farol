package shell

import (
	"context"
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	confinementclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/confinement"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	"github.com/legrch/farol/pkg/fence"
	"github.com/legrch/farol/pkg/profile"
)

// Host is the shell configuration of one launch: the trusted metadata of a
// packaged host if there is any and, on a platform whose own kernel fence needs
// no package, that platform's. A launch without a child identity or the
// mutation journal has no shell, as on macOS.
func Host(packaged *Config, launch Launch) *Config {
	if packaged != nil || !fence.Supported || !launch.SettingsMutations || launch.ChildLaunchID == "" {
		return packaged
	}
	return &Config{
		RuntimeID: launch.ChildLaunchID,
		Home:      launch.Home,
		fenced:    true,
	}
}

// newFenced measures the host and returns its Factory. Whether the running
// kernel can enforce the fence is decided by every start, which refuses.
func newFenced(ctx context.Context, config Config, now clock.Clock, state workspace.Root, valid func(string) bool) (*Client, error) {
	if ctx == nil || ctx.Err() != nil || now == nil || valid == nil || !valid(config.RuntimeID) || strings.Contains(config.RuntimeID, "/") ||
		!profile.ValidPath(config.Home) || !validProtectedState(state) {
		return nil, ErrUnavailable
	}
	system, err := fence.Survey(ctx)
	if err != nil {
		return nil, ErrUnavailable
	}
	return fencedFactory(ctx, config, now, state, valid, system), nil
}

func fencedFactory(ctx context.Context, config Config, now clock.Clock, state workspace.Root, valid func(string) bool, system fence.System) *Client {
	engine := processclient.ExecutablePin(system.Engine)
	// The engine is its own backend, supervisor and mechanism here.
	config.Support = processclient.RootScopedPlatformSupport{
		Backend:   engine,
		Mechanism: engine,
	}
	for _, tool := range system.Tools {
		config.Support.Executables = append(config.Support.Executables, processclient.ExecutablePin(tool))
	}
	f := &Client{
		config:       config,
		lifetime:     ctx,
		clock:        now,
		valid:        valid,
		scratch:      newHostScratch,
		rootIdentity: processclient.LiveRootIdentity,
		protectedState: &processclient.ProtectedBundle{
			Path: state.Path,
			Identity: authority.RootIdentity{
				Device: state.Device,
				Inode:  state.Inode,
			},
		},
	}
	fenced := confinementclient.Config{
		RuntimeID: config.RuntimeID,
		System:    system,
		Lifetime:  ctx,
		Clock:     now,
	}
	fenced.System.Tools = slices.Clone(system.Tools)
	f.prepare = func(ctx context.Context, command processclient.Command, policy processclient.SeatbeltSelection, invocation process.Invocation) (clientport.Prepared, error) {
		return confinementclient.New(ctx, fenced, command, policy, invocation)
	}
	return f
}

func newHostScratch(ctx context.Context) (Scratch, error) {
	return scratchIn(ctx, "/tmp")
}
