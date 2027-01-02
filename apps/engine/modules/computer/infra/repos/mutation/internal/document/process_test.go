package document

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// processFixture is one connector process and its intent.
func processFixture() (process.ConnectorScope, process.Intent) {
	s := process.ConnectorScope{
		Host: connector.Host{
			Client:              identity.ChatGPT,
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			BuildID:             "build",
			RuntimeID:           "runtime",
			LaunchDigest:        strings.Repeat("b", 64),
			ConnectorGeneration: 2,
		},
		OwnerID:            "owner",
		ComputerID:         "computer",
		CallID:             "call",
		ComputerGeneration: 7,
		Generation:         4,
	}
	i := process.Intent{
		OperationID: "op",
		Binding: authority.Binding{
			Identity: authority.Identity{
				OwnerID:   "owner",
				SessionID: "session",
				TaskID:    "task",
				TaskEpoch: 3,
			},
			ParticipantID: "participant",
			TurnID:        "turn",
		},
		Seal: process.Seal{
			Digest:      strings.Repeat("a", 64),
			WorkspaceID: "work",
			Root:        "/workspace/code",
			Cwd:         "/workspace/code/sub",
			RootIdentity: authority.RootIdentity{
				Device: "12",
				Inode:  "34",
			},
		},
		Deadline: time.Unix(1900000000, 123456789),
	}
	return s, i
}

func processChanges() map[string]func(*process.ConnectorScope, *process.Intent) {
	return map[string]func(*process.ConnectorScope, *process.Intent){
		"backend": func(s *process.ConnectorScope, _ *process.Intent) { s.Host.BackendGeneration += "2" },
		"build":   func(s *process.ConnectorScope, _ *process.Intent) { s.Host.BuildID += "2" },
		"runtime": func(s *process.ConnectorScope, _ *process.Intent) { s.Host.RuntimeID += "2" },
		"host-seal": func(s *process.ConnectorScope, _ *process.Intent) {
			s.Host.LaunchDigest = strings.Repeat("d", 64)
		},
		"connector-generation": func(s *process.ConnectorScope, _ *process.Intent) { s.Host.ConnectorGeneration++ },
		"computer-generation":  func(s *process.ConnectorScope, _ *process.Intent) { s.ComputerGeneration++ },
		"generation":           func(s *process.ConnectorScope, _ *process.Intent) { s.Generation++ },
		"call":                 func(s *process.ConnectorScope, _ *process.Intent) { s.CallID += "2" },
		"session":              func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.SessionID += "2" },
		"task":                 func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.TaskID += "2" },
		"epoch":                func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.TaskEpoch++ },
		"participant":          func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.ParticipantID += "2" },
		"turn":                 func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.TurnID += "2" },
		"seal": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Seal.Digest = strings.Repeat("e", 64)
		},
		"workspace": func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.WorkspaceID += "2" },
		"root": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Seal.Root += "2"
			i.Seal.Cwd = i.Seal.Root
		},
		"cwd":    func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.Cwd += "2" },
		"device": func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.RootIdentity.Device = "13" },
		"inode":  func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.RootIdentity.Inode = "35" },
		"write":  func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.Write = true },
		"deadline": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Deadline = i.Deadline.Add(time.Nanosecond)
		},
	}
}

func TestConnectorProcessCanonicalVectorAndFullCounters(t *testing.T) {
	s, i := processFixture()
	want := `{"schemaVersion":4,"kind":"workspace_connector_process","record":{"scope":{"host":{"profileId":"profile","backendGeneration":"backend","buildId":"build","runtimeId":"runtime","launchDigest":"` + strings.Repeat("b", 64) + `","connectorGeneration":"2"},"ownerId":"owner","computerId":"computer","callId":"call","computerGeneration":"7","generation":"4"},"intent":{"operationId":"op","binding":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"3","participantId":"participant","turnId":"turn"},"seal":{"digest":"` + strings.Repeat("a", 64) + `","workspaceId":"work","root":"/workspace/code","cwd":"/workspace/code/sub","device":"12","inode":"34","write":false},"deadlineUnixNano":"1900000000123456789"},"phase":"reserved"}}` + "\n"
	raw, err := EncodeProcess(s, i)
	if err != nil || string(raw) != want {
		t.Fatalf("canonical format drift: %s %v", raw, err)
	}
	for _, counter := range []uint64{0, 1, 9007199254740993, 1<<63 + 3, ^uint64(0)} {
		t.Run(strconv.FormatUint(counter, 10), func(t *testing.T) {
			s.ComputerGeneration, s.Generation, i.Binding.TaskEpoch = counter, counter, counter
			s.Host.ConnectorGeneration = counter
			if counter == 0 {
				s.Host.ConnectorGeneration = 1
			}
			i.Seal.RootIdentity.Device, i.Seal.RootIdentity.Inode = strconv.FormatUint(counter, 10), strconv.FormatUint(counter, 10)
			raw, err := EncodeProcess(s, i)
			if err != nil {
				t.Fatal(err)
			}
			gotScope, gotIntent, err := DecodeProcess(raw)
			if err != nil || gotScope != s || gotIntent.Binding != i.Binding || gotIntent.Seal != i.Seal || !gotIntent.Deadline.Equal(i.Deadline) {
				t.Fatal("counter lost", err)
			}
			if !bytes.Contains(raw, []byte(`"taskEpoch":"`+strconv.FormatUint(counter, 10)+`"`)) {
				t.Fatal("counter not lossless decimal string")
			}
		})
	}
	for _, n := range []int64{1, 1900000000123456789, 1<<63 - 1} {
		i.Deadline = time.Unix(0, n)
		raw, err := EncodeProcess(s, i)
		if err != nil {
			t.Fatal(err)
		}
		_, out, err := DecodeProcess(raw)
		if err != nil || !out.Deadline.Equal(i.Deadline) {
			t.Fatal("deadline did not roundtrip", err)
		}
	}
}

func TestConnectorProcessStrictCanonicalDecode(t *testing.T) {
	s, i := processFixture()
	raw, err := EncodeProcess(s, i)
	if err != nil {
		t.Fatal(err)
	}
	base := string(raw)
	variants := map[string]string{
		"unknown":           strings.Replace(base, `"phase":"reserved"`, `"phase":"reserved","argv":[]`, 1),
		"missing-false":     strings.Replace(base, `,"write":false`, ``, 1),
		"missing":           strings.Replace(base, `"callId":"call",`, ``, 1),
		"duplicate":         strings.Replace(base, `"ownerId":"owner"`, `"ownerId":"owner","ownerId":"owner"`, 1),
		"case":              strings.Replace(base, `"callId"`, `"CallId"`, 1),
		"alternate-version": strings.Replace(base, `"schemaVersion":4`, `"schemaVersion":3`, 1),
		"fraction-version":  strings.Replace(base, `"schemaVersion":4`, `"schemaVersion":4.0`, 1),
		"kind":              strings.Replace(base, `workspace_connector_process`, `workspace_connector_mutation`, 1),
		"terminal":          strings.Replace(base, `"phase":"reserved"`, `"phase":"completed"`, 1),
		"newline":           strings.TrimSuffix(base, "\n"),
		"whitespace":        " " + base,
		"trailing":          base + "{}",
		"escape":            strings.Replace(base, `"call"`, `"\u0063all"`, 1),
		"surrogate":         strings.Replace(base, `"call"`, `"\ud800"`, 1),
		"utf8":              strings.Replace(base, `"call"`, "\"\xff\"", 1),
		"null":              strings.Replace(base, `"callId":"call"`, `"callId":null`, 1),
		"owner-mismatch":    strings.Replace(base, `"binding":{"ownerId":"owner"`, `"binding":{"ownerId":"other"`, 1),
		"oversized":         strings.Repeat(" ", MaxRecordBytes+1),
	}
	for _, field := range []string{"connectorGeneration", "computerGeneration", "generation", "taskEpoch", "device", "inode", "deadlineUnixNano"} {
		old := map[string]string{
			"connectorGeneration": "2",
			"computerGeneration":  "7",
			"generation":          "4",
			"taskEpoch":           "3",
			"device":              "12",
			"inode":               "34",
			"deadlineUnixNano":    "1900000000123456789",
		}[field]
		for _, bad := range []string{"01", "+1", "-1", "1.0", "1e0", "18446744073709551616", "", "9007199254740993.0"} {
			variants[field+"-"+bad] = strings.Replace(base, `"`+field+`":"`+old+`"`, `"`+field+`":"`+bad+`"`, 1)
		}
		variants[field+"-number"] = strings.Replace(base, `"`+field+`":"`+old+`"`, `"`+field+`":`+old, 1)
	}
	variants["deadline-overflow"] = strings.Replace(base, `"1900000000123456789"`, `"9223372036854775808"`, 1)
	variants["deadline-zero"] = strings.Replace(base, `"1900000000123456789"`, `"0"`, 1)
	for name, bad := range variants {
		t.Run(name, func(t *testing.T) {
			if bad == base {
				t.Fatal("ineffective vector")
			}
			_, _, err := DecodeProcess([]byte(bad))
			code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
		})
	}
	if _, err := Decode(raw); err == nil {
		t.Fatal("legacy parser widened to v4")
	}
	state := connectorV3Fixture(t)
	old, _ := Encode(state)
	_, _, err = DecodeProcess(old)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
}

func TestProcessConnectionRoundTrip(t *testing.T) {
	scope, intent := processFixture()
	for _, id := range []string{"", "chatgpt", "other"} {
		scope.ConnectionID = id
		raw, err := EncodeProcess(scope, intent)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := DecodeProcess(raw)
		if err != nil || got != scope {
			t.Fatal("lost connection", id, err)
		}
	}
}

func TestProcessClientEncoding(t *testing.T) {
	scope, intent := processFixture()
	for _, owner := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		scope.Host.Client = owner
		raw, err := EncodeProcess(scope, intent)
		if err != nil || bytes.Contains(raw, []byte(`"client"`)) != (owner == identity.ClaudeLocal) {
			t.Fatal("unexpected process client field", owner, err)
		}
		got, _, err := DecodeProcess(raw)
		if err != nil || got != scope {
			t.Fatal("lost process owner", owner, err)
		}
		if owner == identity.ClaudeLocal {
			for _, name := range []string{"other", "", "chatgpt"} {
				if _, _, err := DecodeProcess(bytes.Replace(raw, []byte(owner), []byte(name), 1)); err == nil {
					t.Fatal("accepted noncanonical client", name)
				}
			}
		}
	}
}
