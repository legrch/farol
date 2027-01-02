package model_test

import (
	"testing"

	modelclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
)

func TestModelFailuresKeepTheirWireCodes(t *testing.T) {
	for code, want := range map[modelclient.Code]string{
		modelclient.Invalid: "CHAT_MODEL_RUNTIME_INVALID",
		modelclient.Changed: "CHAT_MODEL_RUNTIME_CHANGED",
	} {
		if got := code.Error(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
