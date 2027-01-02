// CPU-only fixture of actual Task contracts and native value adapters. It opens
// no host/profile/provider and supplies no execution, account or admission port.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	sourceapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
)

// compose uses the same source model resolver as the engine.
func compose() *sourceapi.Server {
	saved := policy.New(policy.Deps{Decoder: policyclient.JSONDecoder{}, Digester: policyclient.SHA256Digester{}, Supported: []string{"codex"}})
	return sourceapi.New(source.New(settings.JSONDecoder{}, saved))
}

type request struct {
	Settings  string `json:"settings"`
	NowMillis *int64 `json:"nowMillis"`
}
type failure struct {
	Error string `json:"error"`
}

func serve(input io.Reader, output io.Writer) error {
	scanner := bufio.NewScanner(input)
	// The escaped line envelope can exceed the contract's 1MiB snapshot bound.
	scanner.Buffer(make([]byte, 4096), 2<<20)
	encoder := json.NewEncoder(output)
	contract := compose()
	for scanner.Scan() {
		var in request
		if err := json.Unmarshal(scanner.Bytes(), &in); err != nil || in.NowMillis == nil {
			if err := encoder.Encode(failure{source.Invalid}); err != nil {
				return err
			}
			continue
		}
		out, err := contract.Resolve(context.Background(), sourceapi.Request{Settings: []byte(in.Settings), NowMillis: *in.NowMillis})
		if err != nil {
			if err := encoder.Encode(failure{err.Error()}); err != nil {
				return err
			}
		} else if err := encoder.Encode(out); err != nil {
			return err
		}
	}
	return scanner.Err()
}
func main() {
	if err := serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
