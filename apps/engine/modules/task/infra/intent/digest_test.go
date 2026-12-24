package intent

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Every retained operation is matched by the digest of these exact bytes.
func TestOperationDigestInputBytes(t *testing.T) {
	const message = "run <a> & \u2028 проверка"
	binding := task.Binding{Provider: task.Codex, ProfileID: "dev", HostID: "host-A", ProjectID: "project", WorkspaceID: "writer", Project: task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}, Writer: task.Root{Path: "/fixture/writer", Device: "1", Inode: "3", GitCommonDirectory: "/fixture/project/.git"}, ModelAlias: "selected", Model: "installed-model", Effort: "high", ConfigDigest: "config-A"}
	plain := task.Intent{OperationID: "operation", TaskID: "task", Action: task.Create, Binding: binding}
	full := plain
	full.Action = task.Cancel
	full.Admission = task.AdmissionBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 9007199254740993, ParticipantID: "participant", TurnID: "farol-turn"}
	full.Parent = task.Parent{ThreadID: "parent", TurnID: "parent-turn"}
	full.Expected = task.Reference{ThreadID: "thread", TurnID: "turn"}
	full.ExactDispatchID = "dispatch"
	for _, tc := range []struct {
		name            string
		intent          task.Intent
		message, parent string
		want            string
		sha             string
	}{
		{"DigestPlain", plain, message, "", `{"Intent":{"OperationID":"operation","TaskID":"task","Digest":"","Action":"create","Binding":{"Provider":"codex","ProfileID":"dev","HostID":"host-A","ProjectID":"project","WorkspaceID":"writer","Project":{"Path":"/fixture/project","Device":"1","Inode":"2","GitCommonDirectory":"/fixture/project/.git"},"Writer":{"Path":"/fixture/writer","Device":"1","Inode":"3","GitCommonDirectory":"/fixture/project/.git"},"ModelAlias":"selected","Model":"installed-model","Effort":"high","ConfigDigest":"config-A"},"Parent":{"ThreadID":"","TurnID":""},"Expected":{"SessionID":"","ThreadID":"","TurnID":"","InvocationID":""}},"Message":"run \u003ca\u003e \u0026 \u2028 проверка"}`, "d4564151b1176cb51add15ad18fd7e838892ba8f084ed85e573075d05dc6dd38"},
		{"DigestFull", full, "", "", `{"Intent":{"Admission":{"OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"farol-turn"},"OperationID":"operation","TaskID":"task","Digest":"","Action":"cancel","Binding":{"Provider":"codex","ProfileID":"dev","HostID":"host-A","ProjectID":"project","WorkspaceID":"writer","Project":{"Path":"/fixture/project","Device":"1","Inode":"2","GitCommonDirectory":"/fixture/project/.git"},"Writer":{"Path":"/fixture/writer","Device":"1","Inode":"3","GitCommonDirectory":"/fixture/project/.git"},"ModelAlias":"selected","Model":"installed-model","Effort":"high","ConfigDigest":"config-A"},"Parent":{"ThreadID":"parent","TurnID":"parent-turn"},"Expected":{"SessionID":"","ThreadID":"thread","TurnID":"turn","InvocationID":""},"ExactDispatchID":"dispatch"},"Message":""}`, "9c9c15d1c521ccb1f0c3dca01f4d7dbc7efa8b3324114f925baca8bf11766822"},
		{"DigestDispatch", full, message, "parent-dispatch", `{"Intent":{"Admission":{"OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"farol-turn"},"OperationID":"operation","TaskID":"task","Digest":"","Action":"cancel","Binding":{"Provider":"codex","ProfileID":"dev","HostID":"host-A","ProjectID":"project","WorkspaceID":"writer","Project":{"Path":"/fixture/project","Device":"1","Inode":"2","GitCommonDirectory":"/fixture/project/.git"},"Writer":{"Path":"/fixture/writer","Device":"1","Inode":"3","GitCommonDirectory":"/fixture/project/.git"},"ModelAlias":"selected","Model":"installed-model","Effort":"high","ConfigDigest":"config-A"},"Parent":{"ThreadID":"parent","TurnID":"parent-turn"},"Expected":{"SessionID":"","ThreadID":"thread","TurnID":"turn","InvocationID":""},"ExactDispatchID":"dispatch"},"Message":"run \u003ca\u003e \u0026 \u2028 проверка","ExpectedDispatchID":"parent-dispatch"}`, "0b7a81df6866136c577c1174530b4810c6e9f96435a02ef95fd47f35f12b5aa0"},
	} {
		input, got := canonical(tc.intent, tc.message, tc.parent), Fingerprint(tc.intent, tc.message, tc.parent)
		if string(input) != tc.want || got != tc.sha {
			t.Errorf("changed bytes: %s %s\nchanged bytes: %sSHA %s", tc.name, input, tc.name, got)
		}
	}
}
