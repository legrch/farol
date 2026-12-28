package model

import (
	"testing"

	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	modelct "github.com/legrch/farol/apps/engine/modules/task/contracts/policy"
	modelnative "github.com/legrch/farol/apps/engine/modules/task/infra/policy"
)

const modelPolicyFixture = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`

func TestReadyAnswersInProcess(t *testing.T) {
	ready := Ready(modelct.New(modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})))
	for _, row := range []struct {
		config string
		want   bool
	}{{modelPolicyFixture, true}, {`null`, false}} {
		got, err := ready(t.Context(), []byte(row.config), []byte(`{"harness":"codex"}`))
		if err != nil || got != row.want {
			t.Errorf("%s: %v %v", row.config, got, err)
		}
	}
}
