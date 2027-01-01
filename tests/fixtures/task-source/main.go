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

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	sourcesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	policyapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/policy"
	sourceapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
)

// This consumer-owned fixture adapter maps published policy DTOs, with explicit
// Codex selection. Neither selection nor source eligibility is mocked here.
type modelResolver struct{ rules *policyapi.Server }

func (r modelResolver) ResolveTaskSourceModel(ctx context.Context, raw []byte) (capability.TaskSourceModelResolution, error) {
	out, err := r.rules.Resolve(ctx, policyapi.Request{Config: raw, Selection: []byte(`{"harness":"codex"}`)})
	if err != nil {
		return capability.TaskSourceModelResolution{}, err
	}
	mapped := capability.TaskSourceModelResolution{Status: out.Status}
	if out.Selection != nil {
		s := out.Selection
		mapped.Selection = &source.Selection{Harness: s.Harness, ModelAlias: s.ModelAlias, Model: s.Model, Effort: s.Effort, ConfigSHA256: out.ConfigSHA256}
	}
	return mapped, nil
}
func compose() *sourceapi.Server {
	saved := policycap.New(policycap.Deps{Decoder: policyclient.JSONDecoder{}, Digester: policyclient.SHA256Digester{}, Supported: []string{"codex"}})
	rules := policyapi.New(policy.New(policy.Deps{Policy: saved}))
	return sourceapi.New(sourcesvc.New(settings.JSONDecoder{}, modelResolver{rules}))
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
			if err := encoder.Encode(failure{sourcesvc.Invalid}); err != nil {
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
