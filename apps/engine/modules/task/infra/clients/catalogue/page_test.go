package catalogue

import "testing"

func TestModelName(t *testing.T) {
	if !modelName("gpt-5.1_x/y") || modelName("gpt 5") || modelName("gpt:5") {
		t.Fatal("modelName")
	}
}
