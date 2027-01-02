package task

import "testing"

func TestStoredClient(t *testing.T) {
	for _, tc := range []struct {
		client Client
		stored string
	}{{ChatGPT, ""}, {ClaudeLocal, "claude-local"}} {
		got, valid := StoredClient(tc.stored)
		if !valid || got != tc.client || got.Stored() != tc.stored || !got.Owns(AdmissionBinding{Client: tc.stored}) {
			t.Fatal(tc, got, valid)
		}
	}
	// ChatGPT has one stored spelling: the absent one.
	if _, valid := StoredClient("chatgpt"); valid {
		t.Fatal("accepted a second spelling of ChatGPT")
	}
	if _, valid := StoredClient("unknown"); valid || Client("").Valid() {
		t.Fatal("accepted an unknown client")
	}
}

func TestAdmissionKeepsTheOriginalClient(t *testing.T) {
	intent, _ := storedCreate()
	original := intent.Admission
	next := original
	next.TaskEpoch++
	next.TurnID = "next"
	if !next.Advances(original) {
		t.Fatal("same client could not advance")
	}
	next.Client = ClaudeLocal.Stored()
	if next.Advances(original) || AdmissionBinding(next.Current()) != next {
		t.Fatal("turn changed client")
	}
	next.Client = "unknown"
	if next.Valid() {
		t.Fatal("admitted an unknown client")
	}
}
