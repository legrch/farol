package policy

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	policyapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/policy"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
)

const modelPolicyFixture = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`

// resolving answers as it is told and keeps what it was asked.
type resolving struct {
	asked  policyapi.Request
	answer *policyapi.Response
	fails  error
}

func (r *resolving) Resolve(_ context.Context, request policyapi.Request) (*policyapi.Response, error) {
	r.asked = request
	return r.answer, r.fails
}

func TestModelsAskForACodexTask(t *testing.T) {
	modelPolicy := &resolving{answer: &policyapi.Response{Status: "ready"}}
	if !(Models{Policy: modelPolicy}).Ready(t.Context(), 1, nil) || string(modelPolicy.asked.Config) != "null" || string(modelPolicy.asked.Selection) != `{"harness":"codex"}` {
		t.Fatalf("%s %s", modelPolicy.asked.Config, modelPolicy.asked.Selection)
	}
	modelPolicy.fails = errors.New("unavailable")
	if (Models{Policy: modelPolicy}).Ready(t.Context(), 1, nil) {
		t.Fatal("ready without an answer")
	}
}

func TestReadyAnswersInProcess(t *testing.T) {
	models := Models{Policy: policyapi.New(policy.New(policyclient.JSONDecoder{}, policyclient.SHA256Digester{}, []string{"codex"}))}
	saved, err := document.Decode([]byte(modelPolicyFixture))
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		tasks any
		want  bool
	}{{saved, true}, {nil, false}} {
		if got := models.Ready(t.Context(), 1, row.tasks); got != row.want {
			t.Errorf("%v: %v", row.tasks, got)
		}
	}
}
