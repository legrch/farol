package read

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// The cases are the prompts that the desktop wrote before the core did.
func TestThePromptIsTheOneTheDesktopWrote(t *testing.T) {
	data, err := os.ReadFile("../../../../../../tests/fixtures/chatgpt-prompt-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded struct {
		Read []struct {
			Input struct {
				WorkspaceLabel string
				RelativePath   string
				Text           string
			}
			ContextCharacters int
			Text              string
		}
	}
	if err := json.Unmarshal(data, &recorded); err != nil || len(recorded.Read) != 3 {
		t.Fatal(err, len(recorded.Read))
	}
	for _, row := range recorded.Read {
		got, err := Compose(row.Input.WorkspaceLabel, row.Input.RelativePath, row.Input.Text)
		if err != nil || got.Text != row.Text || got.Characters != row.ContextCharacters {
			t.Errorf("%q: %+v %v", row.Input.RelativePath, got, err)
		}
	}
}

func TestAPromptOfTheLimitFitsAndOneByteMoreDoesNot(t *testing.T) {
	empty, err := Compose("w", "p", "")
	if err != nil {
		t.Fatal(err)
	}
	room := PromptLimit - len(empty.Text)
	if got, err := Compose("w", "p", strings.Repeat("a", room)); err != nil || len(got.Text) != PromptLimit {
		t.Fatal(len(got.Text), err)
	}
	for _, text := range []string{strings.Repeat("a", room+1), strings.Repeat("a", ContextLimit+1)} {
		if got, err := Compose("w", "p", text); err != domain.ErrPromptTooLarge || got != (Prompt{}) {
			t.Fatal(len(text), got.Characters, err)
		}
	}
}
