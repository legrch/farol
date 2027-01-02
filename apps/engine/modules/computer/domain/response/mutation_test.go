package response

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestMutation(t *testing.T) {
	sum := sha256.Sum256([]byte("x"))
	digest := hex.EncodeToString(sum[:])
	write := call(t, "op", `{"workspaceId":"w","relativePath":"a","content":"x"}`)
	look := call(t, "", `{"workspaceId":"w","relativePath":"a","operationId":"op"}`)
	record := func(phase, more string) string {
		return `{"execution":{"ownerId":"o","taskId":"t"},"callId":"call","operationId":"op","workspaceId":"w","relativePath":"a",` +
			`"origin":{"binding":{"profileId":"p","connectorGeneration":"1"},"execution":{"ownerId":"o","taskId":"t"},"callId":"call","operation":"write"},"phase":"` + phase + `"` + more + `}`
	}
	receipt := `,"receipt":{"operation":"write","relativePath":"a","bytes":"1","replacements":0,"afterSHA256":"` + digest + `"}`
	failure := func(code, source string) string {
		return `,"failure":{"code":"` + code + `","source":"` + source + `"}`
	}
	done := record("completed", receipt)
	at := func(c Call, data string) Verdict { return Mutation(c, ok(t, data), every) }
	bad := "unknown " + invalidMutation
	verdicts(t, cases{
		"written":                {at(write, done), "ok"},
		"looked at":              {at(look, done), "ok"},
		"of an older connection": {at(look, strings.Replace(done, `"connectorGeneration":"1"`, `"connectorGeneration":"9"`, 1)), "ok"},
		"written by another":     {at(write, strings.Replace(done, `"connectorGeneration":"1"`, `"connectorGeneration":"9"`, 1)), bad},
		"another operation":      {at(write, strings.Replace(done, `"operationId":"op"`, `"operationId":"oq"`, 1)), bad},
		"another owner":          {at(look, strings.ReplaceAll(done, `"ownerId":"o"`, `"ownerId":"x"`)), bad},
		"other bytes":            {at(write, strings.Replace(done, digest, strings.Repeat("0", 64), 1)), bad},
		"a preimage not asked":   {at(write, strings.Replace(done, `"replacements"`, `"beforeSHA256":"x","replacements"`, 1)), bad},
		"done and failed":        {at(write, record("completed", receipt+failure("WORKSPACE_NOT_FOUND", "native-workspace"))), bad},
		"done without a receipt": {at(write, record("completed", "")), bad},
		"failed":                 {at(write, record("failed", failure("WORKSPACE_NOT_FOUND", "native-workspace"))), "refused WORKSPACE_NOT_FOUND"},
		"failed as nobody can":   {at(write, record("failed", failure("GOLDEN", "native-workspace"))), bad},
		"failed with a receipt":  {at(write, record("failed", receipt+failure("WORKSPACE_NOT_FOUND", "native-workspace"))), bad},
		"unknown":                {at(write, record("outcome_unknown", failure(MutationUnknown, "operation-store"))), "unknown " + MutationUnknown},
		"unknown for a reason":   {at(write, record("outcome_unknown", failure("WORKSPACE_NOT_FOUND", "operation-store"))), bad},
		"refused": {Mutation(write, Reply{
			Status: "refused",
			Code:   "X",
		}, every), "refused X"},
		"refused with data": {Mutation(write, Reply{
			Status: "refused",
			Code:   "X",
			Held:   true,
			Data:   document.New(),
		}, every), bad},
		"refused by a sentence": {Mutation(write, Reply{
			Status: "refused",
			Code:   "a b",
		}, every), bad},
		"ok in a form not wanted": {Mutation(write, ok(t, done), func(string, any) bool { return false }), bad},
	})
	for code, want := range map[string]string{
		"AUTHORITY_PATH_DENIED": "workspace_read_only",
		"GOLDEN":                "",
	} {
		if got := Mutation(write, Reply{
			Status:        "refused",
			Code:          code,
			RefusalReason: "workspace_read_only",
		}, every); got.RefusalReason != want {
			t.Errorf("%s: %q", code, got.RefusalReason)
		}
	}
	edit := call(t, "op", `{"workspaceId":"w","relativePath":"a","expectedSHA256":"h","edits":[{},{}]}`)
	edited := func(count string) string {
		return strings.Replace(record("completed", `,"receipt":{"operation":"edit","relativePath":"a","bytes":"1","replacements":`+count+`,"beforeSHA256":"h"}`), `"operation":"write"`, `"operation":"edit"`, 1)
	}
	remove := call(t, "op", `{"workspaceId":"w","relativePath":"a","expectedSHA256":"h"}`)
	removed := strings.Replace(record("completed", `,"removeReceipt":{"operation":"remove","relativePath":"a","beforeSHA256":"h"}`), `"operation":"write"`, `"operation":"remove"`, 1)
	verdicts(t, cases{
		"edited":            {at(edit, edited("2")), "ok"},
		"edited in part":    {at(edit, edited("1")), bad},
		"removed":           {at(remove, removed), "ok"},
		"removed, not told": {at(write, removed), bad},
	})
}
