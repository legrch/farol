package model

import "testing"

func TestModelMethodSetIsClosedAndConcurrent(t *testing.T) {
	methods := compose()
	if len(methods) != 1 {
		t.Fatalf("method set = %v, want exactly task.models.describe", methods)
	}
	method, ok := methods["task.models.describe"]
	if !ok || !method.Concurrent || method.Handle == nil || method.AfterReply != nil {
		t.Fatalf("method = %#v", method)
	}
}
