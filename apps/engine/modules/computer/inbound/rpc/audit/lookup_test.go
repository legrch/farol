package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/pkg/envelope"
	"google.golang.org/protobuf/proto"
)

const lookupBody = `{"writer":"w","requestId":"11111111-2222-4333-8444-555555555555","read":{"ownerId":"o","sessionId":"s","taskId":"t",` +
	`"taskEpoch":"9007199254740993","participantId":"p","turnId":"u","generation":"18446744073709551615","callId":"c","workspaceId":"ws","relativePath":"a"}}`

// retained is a log that holds the refusal lookupBody asks for, under binding.
func retained(binding string) *memory {
	id, workspace, path := "11111111-2222-4333-8444-555555555555", audit.Identity("ws"), "a"
	return &memory{entries: []audit.Entry{{
		Source:            "ChatGPT",
		Kind:              "computer_workspace_read",
		RequestID:         &id,
		DiagnosticBinding: &binding,
		Target: audit.Target{
			WorkspaceIdentity: &workspace,
			RelativePath:      &path,
		},
		ReadDiagnostic: &audit.Diagnostic{
			Stage:  "target",
			Reason: "os_permission_denied",
		},
	}}}
}

func TestAnotherSlotsReadIsNotRetainedForThisClient(t *testing.T) {
	binding := strings.Repeat("a", 64)
	log := openedWith(t, composed(retained(binding)))
	defer log.Close()
	call(t, log.Host(), "operation.log.labels", `{"workspaces":[{"id":"ws","label":"Project"}]}`)
	authorize := func(context.Context, *computerv1.ReadRequest) string { return binding }
	if got := lookedUp(t, log.SocketFor(identity.ChatGPT, authorize), lookupBody); !strings.Contains(got, `"status":"found"`) {
		t.Fatal(got)
	}
	if got := lookedUp(t, log.SocketFor(identity.ClaudeLocal, authorize), lookupBody); got != `{"status":"not_retained"}` {
		t.Fatal(got)
	}
}

func TestALookupRunsUnderTheCurrentPathAuthority(t *testing.T) {
	binding, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	const (
		found       = `{"status":"found","stage":"target","reason":"os_permission_denied"}`
		notRetained = `{"status":"not_retained"}`
		unavailable = `{"status":"unavailable"}`
	)
	whole := &computerv1.ReadRequest{
		OwnerId:       "o",
		SessionId:     "s",
		TaskId:        "t",
		TaskEpoch:     9007199254740993,
		ParticipantId: "p",
		TurnId:        "u",
		Generation:    18446744073709551615,
		CallId:        "c",
		WorkspaceId:   "ws",
		RelativePath:  "a",
	}
	for name, tc := range map[string]struct {
		store *memory
		// grants are the answers of the authority, one for each time it is asked.
		grants []string
		want   string
	}{
		"held before and after":       {retained(binding), []string{binding, binding}, found},
		"held and nothing retained":   {&memory{}, []string{binding, binding}, notRetained},
		"refused or revoked":          {retained(binding), []string{""}, unavailable},
		"foreign":                     {retained(binding), []string{other, other}, unavailable},
		"lost between the looks":      {retained(binding), []string{binding, ""}, unavailable},
		"changed between the looks":   {retained(binding), []string{binding, other}, unavailable},
		"no digest":                   {retained(binding), []string{"granted"}, unavailable},
		"lost and nothing to be told": {&memory{}, []string{binding, ""}, unavailable},
	} {
		t.Run(name, func(t *testing.T) {
			asked := 0
			authorize := func(_ context.Context, in *computerv1.ReadRequest) string {
				if !proto.Equal(in, whole) {
					t.Errorf("asked for another read: %+v", in)
				}
				asked++
				return tc.grants[asked-1]
			}
			log := openedWith(t, composed(tc.store))
			call(t, log.Host(), "operation.log.labels", `{"workspaces":[{"id":"ws","label":"Project"}]}`)
			if got := lookedUp(t, log.SocketFor(identity.ChatGPT, authorize), lookupBody); got != tc.want || asked != len(tc.grants) {
				t.Fatal(got, asked)
			}
			if got := lookedUp(t, log.SocketFor(identity.ChatGPT, nil), lookupBody); got != unavailable {
				t.Fatal("found without an authority", got)
			}
		})
	}
}

// The authority decides over what was asked: a part of a file reaches it as one.
func TestALookupTellsItsAuthorityOfARange(t *testing.T) {
	var asked *computerv1.ReadRange
	authorize := func(_ context.Context, in *computerv1.ReadRequest) string {
		asked = in.Range
		return ""
	}
	body := strings.Replace(lookupBody, `"relativePath":"a"`, `"relativePath":"a","range":{"offset":"8","length":4}`, 1)
	got := lookedUp(t, openedWith(t, composed(&memory{})).SocketFor(identity.ChatGPT, authorize), body)
	if got != `{"status":"unavailable"}` || asked == nil || asked.GetOffset() != 8 || asked.GetLength() != 4 {
		t.Fatal(got, asked)
	}
}

// lookedUp is the answer to one lookup in the bytes that leave.
func lookedUp(t *testing.T, methods map[string]envelope.Method, body string) string {
	t.Helper()
	out, err := methods["operation.log.lookup"].Handle(context.Background(), envelope.Request{
		RequestID: "r",
		Body:      []byte(body),
	})
	if err != nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	return string(out.Data)
}
