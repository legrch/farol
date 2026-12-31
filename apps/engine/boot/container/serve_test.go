package container

import (
	"context"

	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
)

// composed is NewNativeRuntime over a tunnel of its own.
func composed(launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config], generation string) (*container, error) {
	client, desktop := Tunnel()
	return NewNativeRuntime(context.Background(), launch, generation, BuildID, client, desktop)
}
