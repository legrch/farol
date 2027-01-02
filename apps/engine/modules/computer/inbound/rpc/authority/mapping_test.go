package authority

import (
	"reflect"
	"strconv"
	"testing"

	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// What the desktop asks reaches the owner whole, and the text of a command in the
// characters that the digests of a stop are taken over.
func TestACommandReachesItsOwnerWhole(t *testing.T) {
	r := answering()
	methods, revision := served(t, r), uint64(7)
	last, asked := ^uint64(0), 0
	for body, want := range map[string]authoritycap.ApplyCommand{
		`{"command":"{ \"kind\": \"a<&>\u2028é\" }","change":{"kind":"rename","now":"n","revision":"7","input":"{ \"name\": \"<a>\" }"}}`: {
			Command: "{ \"kind\": \"a<&>\u2028é\" }",
			Change: &authority.Change{
				Kind:     "rename",
				Now:      "n",
				Revision: &revision,
				Input:    []byte(`{ "name": "<a>" }`),
			}},
		`{"command":"{}","change":{"kind":"rename","now":"","input":"{}"}}`: {
			Command: "{}",
			Change: &authority.Change{
				Kind:  "rename",
				Input: []byte(`{}`),
			},
		},
		`{"command":"{}","add":{"selectionId":"s","access":"read"}}`: {
			Command: "{}",
			Add: &authority.Addition{
				SelectionID: "s",
				Access:      authority.ReadAccess,
			},
		},
		`{"command":"{}","add":{"picked":{"answer":"chosen","root":"/r","label":"l","identity":{"device":"1","inode":"2"}},"access":"write"}}`: {
			Command: "{}",
			Add: &authority.Addition{
				Access: authority.WriteAccess,
				Picked: &authority.Picked{
					Answer: "chosen",
					Root:   "/r",
					Label:  "l",
					Identity: authority.RootIdentity{
						Device: "1",
						Inode:  "2",
					},
				},
			},
		},
		`{"command":"{}","add":{"picked":{"answer":"cancelled"}}}`: {
			Command: "{}",
			Add:     &authority.Addition{Picked: &authority.Picked{Answer: "cancelled"}},
		},
		`{"command":"{}","verify":{"workspaceId":"w","checkId":"c","expectedRevision":"18446744073709551615","runtime":"r"}}`: {
			Command: "{}",
			Verify: &authority.Verification{
				WorkspaceID: "w",
				CheckID:     "c",
				Runtime:     "r",
				Revision:    &last,
			},
		},
		`{"command":"{}","verify":{"workspaceId":"w"}}`: {
			Command: "{}",
			Verify:  &authority.Verification{WorkspaceID: "w"},
		},
		`{"command":"{}","codex":{}}`:            {Command: "{}", Codex: &settings.CodexChoice{}},
		`{"command":"{}","codex":{"path":"/c"}}`: {Command: "{}", Codex: &settings.CodexChoice{Path: "/c"}},
		`{"command":"{}","codex":{"path":"/c","expected":{"canonicalPath":"/d","sha256":"x"}}}`: {
			Command: "{}",
			Codex: &settings.CodexChoice{
				Path: "/c",
				Expected: &settings.Codex{
					ExecutablePath:   "/d",
					ExecutableSHA256: "x",
				},
			},
		},
	} {
		r.applied, asked = nil, asked+1
		if call(t, t.Context(), methods, changeName, "change-"+strconv.Itoa(asked), body); len(r.applied) != 1 || !reflect.DeepEqual(r.applied[0], want) {
			t.Fatalf("%s\n%+v", body, r.applied)
		}
	}
}

func TestEveryStatusHasItsName(t *testing.T) {
	for status, want := range map[authoritycap.Status]string{
		authoritycap.Done:    "done",
		authoritycap.Refused: "refused",
		authoritycap.Unknown: "unknown",
	} {
		if statuses[status] != want {
			t.Fatal(status, statuses[status])
		}
	}
}

type freshIDs func() string

func (f freshIDs) NewID() string {
	return f()
}
