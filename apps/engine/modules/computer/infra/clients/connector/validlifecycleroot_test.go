package connector

import "testing"

func TestValidLifecycleRootUsesTheComposedRule(t *testing.T) {
	codec := Codec{LifecycleRoot: func(path string) bool { return path == "/profile" }}
	if !codec.ValidLifecycleRoot("/profile") || codec.ValidLifecycleRoot("/other") {
		t.Fatal("the rule was not applied")
	}
}
