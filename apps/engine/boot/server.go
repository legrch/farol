package boot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"

	"github.com/legrch/farol/apps/engine/boot/container"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	computerlaunchcli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	shellclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	tasklaunchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	"github.com/legrch/farol/pkg/envelope"
	desktopserver "github.com/legrch/farol/pkg/server"
)

// refuse answers a handshake as the server of this build would, with a refusal.
func refuse(in io.Reader, out io.Writer, code string) error {
	return desktopserver.Refuse(in, out, BuildID, code)
}

func serve(ctx context.Context, profileID string, launch *computerlaunchcli.Launch[*tasklaunchcli.Read, *shellclient.Config], in io.ReadCloser, out io.WriteCloser) (result error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return computerlaunchcli.Unconfirmed(err)
	}
	generation := hex.EncodeToString(bytes[:])
	client, conduit := container.Tunnel()
	// The anchor ends the tunnel's group when this process ends, however it
	// ends; closing also joins the calls under way.
	defer func() {
		// A failed close joins the result and hides nothing that came before.
		_, err := conduit.Close(context.Background(), tunnelsvc.CloseCommand{})
		if err != nil {
			result = errors.Join(result, err)
		}
	}()
	own, err := container.ServeMethods(client, conduit)
	if err != nil {
		return computerlaunchcli.Unconfirmed(err)
	}
	// The runtime is composed over this process's tunnel.
	compose := func(ctx context.Context, launch computerlaunchcli.Launch[*tasklaunchcli.Read, *shellclient.Config], generation string) (computerlaunchcli.Application[map[string]envelope.Method], error) {
		runtime, err := container.NewNativeRuntime(ctx, launch, generation, BuildID, client, conduit)
		if err != nil {
			return nil, err
		}
		return runtime, nil
	}
	return computerlaunchcli.Host(ctx, launch, generation, compose, func(native map[string]envelope.Method) error {
		methods, err := computerlaunchcli.Merge(envelope.Merge, own, native)
		if err != nil {
			return computerlaunchcli.Unconfirmed(err)
		}
		server, err := desktopserver.New(desktopserver.Config{
			BuildID:          BuildID,
			ProfileID:        profileID,
			Generation:       generation,
			Methods:          methods,
			SavedSettings:    launch != nil && launch.SavedSettings,
			ProfileMutations: launch.Mutations(),
		})
		if err != nil {
			return computerlaunchcli.Unconfirmed(err)
		}
		return server.Serve(ctx, in, out)
	})
}
