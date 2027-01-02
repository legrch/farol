package read

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func sending() wire.ChatReadonlySubmit {
	model := "alias"
	return wire.ChatReadonlySubmit{
		OperationId: id,
		Facts:       wire.ChatTaskFacts{BuildId: "build"},
		Saved:       true,
		Confirmed:   true,
		Requested:   wire.ChatModelRequest{Model: &model},
		Profiles:    []wire.ChatBrowserModelProfile{},
		Policy: wire.ChatModelPolicy{
			DefaultHarness: "h",
			Harnesses: []wire.ChatHarnessPolicy{{
				Name:         "h",
				DefaultModel: "alias",
				Models: []wire.ChatConfiguredModel{{
					Alias: "alias",
					Model: "m",
				}},
			}},
		},
	}
}

func captured() selection.Capture {
	return selection.Capture{Selection: selection.Selection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountID: key,
		ModelID:   "m",
		Effort:    "high",
		Mode:      "standard",
	},
		Resolution: selection.ModelResolution{ConfigSHA256: strings.Repeat("c", 64)}}
}

func submitted(t *testing.T, owner *owned, body wire.ChatReadonlySubmit) wire.ChatReadonlySubmitted {
	t.Helper()
	out := call(t, owner, "submit", "send", body)
	var answer wire.ChatReadonlySubmitted
	if err := json.Unmarshal(out.Data, &answer); err != nil || out.Status != "ok" || wire.Validate("ChatReadonlySubmitted", out.Data) != nil {
		t.Fatal(out, err)
	}
	return answer
}

func TestASendIsTakenWholeAndAnswersItsTurn(t *testing.T) {
	running := read.Turn{
		HandleID: "handle",
		Binding: turn.TurnBinding{
			ProfileID:         "p",
			BackendGeneration: "b",
			OwnerID:           "o",
			SessionID:         "s",
			TaskID:            "t",
			TaskEpoch:         1,
			ParticipantID:     "a",
			TurnID:            "u",
			OperationID:       "i",
			TurnGeneration:    2,
		},
	}
	owner := &owned{sent: readsvc.SubmitPreviewResult{Started: &readsvc.Started{
		Turn:    running,
		Capture: captured(),
	}}}
	answer := submitted(t, owner, sending())
	if answer.Dropped || answer.Code != nil || answer.Started.Handle.HandleId != "handle" || answer.Started.Handle.Binding.TurnGeneration != "2" || answer.Started.Selection.AccountId != key {
		t.Fatal(answer)
	}
	selected := `{"provider":"farol","alias":"chatgpt","accountId":"` + key + `","modelId":"m","effort":"high","mode":"standard","connectorId":"","connectorGrantId":"","toolsEnabled":false}`
	want := `{"dropped":false,"started":{"handle":{"handleId":"handle","binding":{"profileId":"p","backendGeneration":"b","ownerId":"o","sessionId":"s","taskId":"t","taskEpoch":"1","participantId":"a","turnId":"u","operationId":"i","turnGeneration":"2"}},` +
		`"selection":` + selected + `,"resolution":{"requestedAlias":"a","requestedExecutor":"e","requestedEffort":"","requestedMode":"","configSHA256":"` + strings.Repeat("c", 64) + `","translationId":"i","resolved":` + selected + `},` +
		`"required":{"model":false,"effort":false,"mode":false,"connector":false}}}`
	if out := call(t, owner, "submit", "send", sending()); string(out.Data) != want {
		t.Fatal(string(out.Data))
	}
	got := owner.said.(readsvc.SubmitPreviewCommand)
	if got.OperationID != "send" || got.ID != id || !got.Saved || !got.Confirmed || got.Facts != (task.Facts{Build: "build"}) || got.Policy.DefaultHarness != "h" || *got.Request.Model != "alias" || got.Request.Effort != nil {
		t.Fatal(got)
	}
	// A capture the wire cannot answer with is refused before it is promoted.
	broken := captured()
	broken.Selection.ModelID = strings.Repeat("m", 129)
	invalid := captured()
	invalid.Selection.ModelID = "\xff"
	if !owner.valid(captured()) || owner.valid(broken) || owner.valid(invalid) {
		t.Fatal("validity")
	}
}

// asking is a Send with two of everything that a model question lists.
func asking() wire.ChatReadonlySubmit {
	body := sending()
	profile := func(name string) wire.ChatBrowserModelProfile {
		return wire.ChatBrowserModelProfile{
			Id:            name,
			Executor:      "chatgpt",
			RuntimeModel:  "chatgpt",
			ModelId:       name,
			DefaultEffort: "high",
			Mode:          "standard",
			Efforts:       []wire.ChatModelEffort{{Requested: "high", Resolved: "high"}, {Requested: "low", Resolved: "low"}},
		}
	}
	body.Profiles = []wire.ChatBrowserModelProfile{profile("one"), profile("two")}
	body.Policy.Harnesses = append(body.Policy.Harnesses, wire.ChatHarnessPolicy{
		Name:         "other",
		DefaultModel: "alias",
		Models:       []wire.ChatConfiguredModel{{Alias: "alias", Model: "m"}, {Alias: "second", Model: "n"}},
	})
	return body
}

// The digest names the model question alone, so a captured model is never taken
// for another question. The lists keep their order in it.
func TestTheDigestIsThatOfTheWholeModelQuestion(t *testing.T) {
	digest := func(operation string, change func(*wire.ChatReadonlySubmit)) [32]byte {
		t.Helper()
		body := asking()
		change(&body)
		owner := &owned{sent: readsvc.SubmitPreviewResult{Code: "CHATGPT_TASK_PREVIEW_EXPIRED"}}
		if out := call(t, owner, "submit", operation, body); out.Status != "ok" {
			t.Fatal(out)
		}
		return owner.said.(readsvc.SubmitPreviewCommand).Digest
	}
	asked := digest("send", func(*wire.ChatReadonlySubmit) {})
	for name, change := range map[string]func(*wire.ChatReadonlySubmit){
		"facts":     func(b *wire.ChatReadonlySubmit) { b.Facts.BuildId = "other" },
		"saved":     func(b *wire.ChatReadonlySubmit) { b.Saved = false },
		"confirmed": func(b *wire.ChatReadonlySubmit) { b.Confirmed = false },
		"task":      func(b *wire.ChatReadonlySubmit) { b.OperationId = strings.Replace(id, "0", "1", 1) },
	} {
		if digest("another", change) != asked {
			t.Error(name, "is no part of the question")
		}
	}
	seen := map[[32]byte]string{asked: "the question"}
	for name, change := range map[string]func(*wire.ChatReadonlySubmit){
		"requested":         func(b *wire.ChatReadonlySubmit) { b.Requested = wire.ChatModelRequest{} },
		"default harness":   func(b *wire.ChatReadonlySubmit) { b.Policy.DefaultHarness = "other" },
		"configured model":  func(b *wire.ChatReadonlySubmit) { b.Policy.Harnesses[1].Models[1].Model = "o" },
		"harness order":     func(b *wire.ChatReadonlySubmit) { slices.Reverse(b.Policy.Harnesses) },
		"model order":       func(b *wire.ChatReadonlySubmit) { slices.Reverse(b.Policy.Harnesses[1].Models) },
		"profile":           func(b *wire.ChatReadonlySubmit) { b.Profiles[1].ModelId = "three" },
		"required control":  func(b *wire.ChatReadonlySubmit) { b.Profiles[0].Required.Effort = true },
		"profile left out":  func(b *wire.ChatReadonlySubmit) { b.Profiles = b.Profiles[:1] },
		"profile order":     func(b *wire.ChatReadonlySubmit) { slices.Reverse(b.Profiles) },
		"order of efforts":  func(b *wire.ChatReadonlySubmit) { slices.Reverse(b.Profiles[0].Efforts) },
		"resolution effort": func(b *wire.ChatReadonlySubmit) { b.Profiles[0].Efforts[0].Resolved = "max" },
	} {
		got := digest("send", change)
		if other, taken := seen[got]; taken {
			t.Errorf("%s has the digest of %s", name, other)
		}
		seen[got] = name
	}
}

func TestARefusedSendNamesItsReason(t *testing.T) {
	owner := &owned{sent: readsvc.SubmitPreviewResult{
		Code:    "CHATGPT_TASK_PREVIEW_EXPIRED",
		Dropped: true,
	}}
	if answer := submitted(t, owner, sending()); answer.Started != nil || !answer.Dropped || *answer.Code != "CHATGPT_TASK_PREVIEW_EXPIRED" {
		t.Fatal(answer)
	}
	if out := call(t, owner, "submit", "send", sending()); string(out.Data) != `{"code":"CHATGPT_TASK_PREVIEW_EXPIRED","dropped":true}` {
		t.Fatal(string(out.Data))
	}
	unread := sending()
	unread.Policy.Harnesses = []wire.ChatHarnessPolicy{}
	owner.said = nil
	if out := call(t, owner, "submit", "send", unread); out.Status != "refused" || out.Code != "CHATGPT_CONVERSATION_REFUSED" || owner.said != nil {
		t.Fatal(out)
	}
}
