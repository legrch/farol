package archive

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	archivesvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func TestArchiveIngressPreservesEmptyMultilineAndMaximumStoredText(t *testing.T) {
	for _, text := range []string{"", "first line\n<script>plain text</script> ✓", strings.Repeat("x", 8192), strings.Repeat("✓", 2730) + "ab"} {
		t.Run(strconv.Itoa(len(text)), func(t *testing.T) {
			digest := [32]byte{1}
			summary := repoport.ArchiveSummary{
				Key:               strings.Repeat("a", 64),
				Digest:            digest,
				ProfileID:         "profile",
				OwnerID:           "owner",
				BackendGeneration: "original",
				OperationID:       "original-operation",
				ResultID:          "stored-result",
				RecordedOutcome:   "completed",
				Bytes:             len(text),
			}
			store := &archiveStoreFixture{reply: &repoport.ArchivedReply{
				Summary: summary,
				Text:    text,
			}}
			a := &authority{}
			service, err := archivesvc.New(journal.Scope{
				ProfileID:         "profile",
				BackendGeneration: "recovery",
			}, archivesvc.Deps{
				Authority: a,
				Store:     store,
			})
			if err != nil {
				t.Fatal(err)
			}
			query, _ := json.Marshal(wire.ChatArchiveReadRequest{
				Key:    summary.Key,
				Digest: "01" + strings.Repeat("00", 31),
			})
			out, err := served(t, service)["chat.retired.read"].Handle(context.Background(), envelope.Request{Body: query})
			if err != nil || out.Status != "ok" || wire.Validate("ChatArchiveReply", out.Data) != nil {
				t.Fatal("literal retained text rejected", out, err)
			}
			var reply wire.ChatArchiveReply
			if json.Unmarshal(out.Data, &reply) != nil || reply.Text != text || int(reply.Summary.Bytes) != len(text) || reply.Observation != "stored_unconfirmed" {
				t.Fatal("retained bytes or provenance changed")
			}
		})
	}
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/desktop/chat-archive.json")
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if json.Unmarshal(raw, &value) != nil {
		t.Fatal("fixture decode")
	}
	value["text"] = strings.Repeat("x", 8193)
	raw, err = json.Marshal(value)
	if err != nil || wire.Validate("ChatArchiveReply", raw) == nil {
		t.Fatal("oversized stored text accepted")
	}
}

// Unlike the handler before the typed contract, which judged the digest first
// and refused: a caller that left before the method began is told so.
func TestACallerThatLeftIsToldSoOverAZeroDigest(t *testing.T) {
	got := query{
		method: "read",
		body:   `{"key":"` + strings.Repeat("a", 64) + `","digest":"` + strings.Repeat("0", 64) + `"}`,
		left:   true,
	}.run(t)
	if got != (recorded{
		Status: "unavailable",
		Code:   "CHAT_ARCHIVE_UNAVAILABLE",
	}) {
		t.Fatalf("%+v", got)
	}
}
