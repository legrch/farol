package model

import (
	"testing"

	modelct "github.com/legrch/farol/modules/task/contracts/modelpolicy"
)

func TestModelMethodSetIsClosedAndConcurrent(t *testing.T) {
	service, decoder := composeService()
	methods := Methods(modelct.New(service), modelct.NewCatalogue(service, decoder))
	if len(methods) != 2 {
		t.Fatalf("method set = %v, want exactly task.model.resolve and task.models.describe", methods)
	}
	for _, name := range []string{"task.model.resolve", "task.models.describe"} {
		method, ok := methods[name]
		if !ok || !method.Concurrent || method.Handle == nil || method.AfterReply != nil {
			t.Fatalf("%s = %#v", name, method)
		}
	}
}
