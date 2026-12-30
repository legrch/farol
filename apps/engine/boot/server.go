package boot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"

	"github.com/legrch/farol/apps/engine/boot/container"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	"github.com/legrch/farol/pkg/envelope"
	desktopserver "github.com/legrch/farol/pkg/server"
)

func Serve(ctx context.Context, profileID string, in io.ReadCloser, out io.WriteCloser) error {
	return serve(ctx, profileID, nil, in, out)
}

// refuse answers a handshake as the server of this build would, with a refusal.
func refuse(in io.Reader, out io.Writer, code string) error {
	return desktopserver.Refuse(in, out, BuildID, code)
}

func serve(ctx context.Context, profileID string, launch *launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config], in io.ReadCloser, out io.WriteCloser) (result error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return launchcommand.Unconfirmed(err)
	}
	generation := hex.EncodeToString(bytes[:])
	tunnel := container.Tunnel()
	// The anchor ends the tunnel's group when this process ends, however it
	// ends; closing also joins the calls under way.
	defer func() {
		// A failed close joins the result and hides nothing that came before.
		_, err := tunnel.Close(context.Background(), tunnelsvc.CloseCommand{})
		if err != nil {
			result = errors.Join(result, err)
		}
	}()
	own, err := container.ServeMethods(tunnel)
	if err != nil {
		return launchcommand.Unconfirmed(err)
	}
	// As NewNativeRuntime composes it, joined with the tunnel before it serves.
	compose := func(ctx context.Context, launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config], generation string) (launchcommand.Application[map[string]envelope.Method], error) {
		runtime, err := container.NewNativeRuntime(ctx, launch, generation, BuildID)
		if err != nil {
			return nil, err
		}
		runtime.Connect(tunnel)
		return runtime, nil
	}
	return launchcommand.Host(ctx, launch, generation, compose, func(native map[string]envelope.Method) error {
		methods, err := envelope.Merge(own, native)
		if err != nil {
			return launchcommand.Unconfirmed(errors.New("native_method_conflict"))
		}
		server, err := desktopserver.New(desktopserver.Config{BuildID: BuildID, ProfileID: profileID, Generation: generation, Methods: methods, SavedSettings: launch != nil && launch.SavedSettings, ProfileMutations: launch.Mutations()})
		if err != nil {
			return launchcommand.Unconfirmed(err)
		}
		return server.Serve(ctx, in, out)
	})
}

// NewNativeRuntime composes the native application of one checked launch under
// this build. A failed composition offers no application at all.
func NewNativeRuntime(ctx context.Context, launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config], generation string) (launchcommand.Application[map[string]envelope.Method], error) {
	runtime, err := container.NewNativeRuntime(ctx, launch, generation, BuildID)
	if err != nil {
		return nil, err
	}
	return runtime, nil
}
