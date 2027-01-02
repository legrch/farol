package registry

import (
	"context"
	"strings"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/outcome"
)

// How a look at a running command waits, by the test's own clock.
func TestLooksAtACommand(t *testing.T) {
	transcripts := object(read(t, golden+"sessions/shell-read.json"))
	for _, name := range transcripts.Keys() {
		value, _ := transcripts.Member(name)
		r := recorded(t, object(value))
		s := r.open(t)
		for i, params := range r.calls {
			s.engine.again = r.waits[i] != "< 1 s"
			began := s.clock.Now()
			s.call(t, params.Text("name"), arguments(params), r.results[i])
			waited := s.clock.Now().Sub(began)
			within := map[string]bool{
				"< 1 s":       waited < time.Second,
				"1 to 8 s":    waited >= time.Second && waited < lookTime,
				"8 s or more": waited == lookTime,
			}
			if !within[r.waits[i]] {
				t.Errorf("%s: waited %v, recorded %s", name, waited, r.waits[i])
			}
		}
	}
}

// A look ends with the answer it has when nobody waits for it any more.
func TestALookEndsWithItsConnection(t *testing.T) {
	transcripts := object(read(t, golden+"sessions/shell-read.json"))
	tried := 0
	for i, wait := range []string{"8 s or more"} {
		for _, name := range transcripts.Keys() {
			value, _ := transcripts.Member(name)
			r := recorded(t, object(value))
			if r.waits[0] != wait || len(r.calls) != 1 {
				continue
			}
			tried++
			s := r.open(t)
			s.engine.again = true
			close(s.gate.over)
			if _, err := s.Call(context.Background(), capabilityport.CallParams{
				Name:      r.calls[0].Text("name"),
				Arguments: arguments(r.calls[0]),
			}); err != nil || len(s.engine.asked) != 1 {
				t.Errorf("%d %s: asked %d times, %v", i, name, len(s.engine.asked), err)
			}
		}
	}
	if tried == 0 {
		t.Error("no recorded look lasts")
	}
}

var commandMethods = []string{"computer.process.start", "computer.process.read", "computer.process.cancel", "computer.process.list", "computer.process.input"}

const commandExecution = `"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"1"},"callId":"<UUID_1>"`

// lostCommand is a connection in one mode whose engine takes one request and
// never answers it.
func lostCommand(t *testing.T, level authority.Commands) session {
	t.Helper()
	s := openCommands(t, commandMethods, []exchange{{err: context.DeadlineExceeded}}, nil, level)
	s.engine.anything = true
	return s
}

// refusedForTheMode says that a call reached neither the engine nor the log and
// was told what the mode in force takes.
func refusedForTheMode(t *testing.T, s session, raw []byte, message string) {
	t.Helper()
	answer := object(object(decoded(t, raw)).At("structuredContent"))
	if answer.Text("code") != "PROCESS_ACCESS_MISMATCH" || answer.Text("retry") != "corrected" || answer.Text("status") != "refused" || answer.Text("message") != message {
		t.Fatal("wrong refusal", string(raw))
	}
	if len(s.engine.asked) != 0 || len(s.log.begun) != 0 || s.gate.last.Effect {
		t.Fatal("a mismatch was dispatched or recorded", s.engine.asked)
	}
}

func decoded(t *testing.T, raw []byte) any {
	t.Helper()
	value, err := document.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestEveryFormOfACommandStart(t *testing.T) {
	for _, level := range []authority.Commands{authority.WorkspaceCommands, authority.FullCommands} {
		full := level == authority.FullCommands
		message := outcome.StartsWorkspace
		if full {
			message = outcome.StartsFull
		}
		for _, access := range []string{"", `,"access":"workspace"`, `,"access":"full"`} {
			for _, write := range []string{"", `,"write":true`, `,"write":false`} {
				for _, folder := range []string{"", `,"workspaceId":"work"`} {
					for _, open := range []string{"", `,"keepStdinOpen":true`, `,"keepStdinOpen":false`} {
						for _, cwd := range []string{".", "/tmp", "../outside"} {
							request := `{"operationId":"op","command":"true","relativeCwd":"` + cwd + `"` + access + write + folder + open + `}`
							fits := access != `,"access":"full"` && write != "" && folder != "" && open == "" && cwd == "."
							if full {
								fits = access == `,"access":"full"` && write == ""
							}
							s := lostCommand(t, level)
							raw, err := s.Call(t.Context(), capabilityport.CallParams{
								Name:      "computer_shell_start",
								Arguments: []byte(request),
							})
							if err != nil {
								t.Fatal(err)
							}
							if !fits {
								refusedForTheMode(t, s, raw, message)
							} else if len(s.engine.asked) != 1 {
								t.Fatal(level, request, string(raw))
							}
						}
					}
				}
			}
		}
	}
}

// A caller that holds the form of the mode left behind is told the form of the
// one in force, and its corrected call runs once under the same operation ID.
func TestACorrectedStartRunsOnceAfterASwitch(t *testing.T) {
	const restricted = `"workspaceId":"work","relativeCwd":".","command":"true","write":false`
	const unrestricted = `"relativeCwd":".","command":"true","access":"full"`
	for _, tc := range []struct {
		level  authority.Commands
		stale  string
		fixed  string
		sent   string
		answer string
	}{
		{authority.FullCommands, restricted, unrestricted, unrestricted, outcome.StartsFull},
		{authority.WorkspaceCommands, unrestricted, restricted + `,"access":"workspace"`, restricted, outcome.StartsWorkspace},
	} {
		reply := object(decoded(t, []byte(`{"status":"ok","data":{`+commandExecution+`,"operationId":"op","handle":"handle"}}`)))
		s := openCommands(t, commandMethods, []exchange{{
			method:      commandMethods[0],
			operationID: "op",
			body:        "{" + tc.sent + "," + commandExecution + "}",
			reply:       reply,
		}}, nil, tc.level)
		raw, err := s.Call(t.Context(), capabilityport.CallParams{
			Name:      "computer_shell_start",
			Arguments: []byte(`{"operationId":"op",` + tc.stale + `}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		refusedForTheMode(t, s, raw, tc.answer)
		raw, err = s.Call(t.Context(), capabilityport.CallParams{
			Name:      "computer_shell_start",
			Arguments: []byte(`{"operationId":"op",` + tc.fixed + `}`),
		})
		if err != nil || !strings.Contains(string(raw), `"status":"ok"`) || len(s.engine.asked) != 1 || len(s.log.begun) != 1 {
			t.Fatal(tc.level, string(raw), err)
		}
	}
}

func TestAReadFitsTheModeInForce(t *testing.T) {
	const target = `"operationId":"op","handle":"h"`
	for _, tc := range []struct {
		more       string
		restricted bool
	}{
		{``, true}, {`,"tail":false`, true}, {`,"stdoutOffset":4194304,"stderrOffset":4194304`, true},
		{`,"tail":true`, false}, {`,"stdoutOffset":4194305`, false}, {`,"stderrOffset":9007199254740991`, false},
	} {
		for _, level := range []authority.Commands{authority.WorkspaceCommands, authority.FullCommands} {
			s := lostCommand(t, level)
			raw, err := s.Call(t.Context(), capabilityport.CallParams{
				Name:      "computer_shell_read",
				Arguments: []byte("{" + target + tc.more + "}"),
			})
			if err != nil {
				t.Fatal(err)
			}
			if level == authority.WorkspaceCommands && !tc.restricted {
				refusedForTheMode(t, s, raw, outcome.ReadsWorkspace)
			} else if len(s.engine.asked) != 1 {
				t.Fatal(level, tc.more, string(raw))
			}
		}
	}
	// The engine takes no tail at all from Workspace only.
	s := openCommands(t, commandMethods, []exchange{{
		method: commandMethods[1],
		body:   "{" + target + `,"stdoutOffset":"0","stderrOffset":"0",` + commandExecution + "}",
		err:    context.DeadlineExceeded,
	}}, nil, authority.WorkspaceCommands)
	if _, err := s.Call(t.Context(), capabilityport.CallParams{
		Name:      "computer_shell_read",
		Arguments: []byte("{" + target + `,"tail":false}`),
	}); err != nil || len(s.engine.asked) != 1 {
		t.Fatal(err)
	}
}

// A start whose outcome this connection holds, lost or not, is never offered
// for sending again because a later call used the other form.
func TestASentStartIsNotCorrected(t *testing.T) {
	const restricted = `"workspaceId":"work","relativeCwd":".","command":"true","write":false`
	const unrestricted = `"relativeCwd":".","command":"true","access":"full"`
	for _, level := range []authority.Commands{authority.WorkspaceCommands, authority.FullCommands} {
		right, wrong := restricted, unrestricted
		if level == authority.FullCommands {
			right, wrong = unrestricted, restricted
		}
		reply := object(decoded(t, []byte(`{"status":"ok","data":{`+commandExecution+`,"operationId":"op","handle":"handle"}}`)))
		for name, answered := range map[string]exchange{
			"lost":    {err: context.DeadlineExceeded},
			"started": {reply: reply},
		} {
			s := openCommands(t, commandMethods, []exchange{answered}, nil, level)
			s.engine.anything = true
			if _, err := s.Call(t.Context(), capabilityport.CallParams{
				Name:      "computer_shell_start",
				Arguments: []byte(`{"operationId":"op",` + right + `}`),
			}); err != nil {
				t.Fatal(err)
			}
			raw, err := s.Call(t.Context(), capabilityport.CallParams{
				Name:      "computer_shell_start",
				Arguments: []byte(`{"operationId":"op",` + wrong + `}`),
			})
			if err != nil {
				t.Fatal(err)
			}
			answer := object(object(decoded(t, raw)).At("structuredContent"))
			if answer.Text("status") != "unknown" || answer.Text("code") != "PROCESS_OUTCOME_UNKNOWN" || answer.Text("retry") != "never" ||
				!strings.Contains(answer.Text("message"), "do not start it again") || len(s.engine.asked) != 1 || len(s.log.begun) != 1 {
				t.Fatal(level, name, string(raw))
			}
		}
	}
}

// Without commands no form runs, so none is offered as a correction.
func TestAStartWithoutCommandsIsRefused(t *testing.T) {
	for _, level := range []authority.Commands{authority.NoCommands, authority.VerificationCommands} {
		for _, form := range []string{`"workspaceId":"work","write":false`, `"access":"full"`, `"write":true`} {
			s := lostCommand(t, level)
			raw, err := s.Call(t.Context(), capabilityport.CallParams{
				Name:      "computer_shell_start",
				Arguments: []byte(`{"operationId":"op","command":"true","relativeCwd":".",` + form + `}`),
			})
			if err != nil {
				t.Fatal(err)
			}
			answer := object(object(decoded(t, raw)).At("structuredContent"))
			if answer.Text("status") != "refused" || answer.Text("code") != "AUTHORITY_COMMAND_DENIED" || answer.Text("retry") != "never" ||
				answer.Text("message") != outcome.StartsOff || len(s.engine.asked) != 0 || len(s.log.begun) != 0 {
				t.Fatal(level, form, string(raw))
			}
		}
		// A read of an existing command is the engine's to judge.
		for _, more := range []string{``, `,"tail":true`, `,"stdoutOffset":4194305`} {
			s := lostCommand(t, level)
			raw, err := s.Call(t.Context(), capabilityport.CallParams{
				Name:      "computer_shell_read",
				Arguments: []byte(`{"operationId":"op","handle":"h"` + more + `}`),
			})
			if err != nil || len(s.engine.asked) != 1 || strings.Contains(string(raw), "Workspace only") {
				t.Fatal(level, more, string(raw), err)
			}
		}
	}
}

// Full starts are sent once, and a directory is checked in either mode.
func TestAStartIsCheckedAndSentOnce(t *testing.T) {
	const name = "computer_shell_start"
	for _, level := range []authority.Commands{authority.FullCommands, authority.WorkspaceCommands} {
		full := level == authority.FullCommands
		fields := `"workspaceId":"work","relativeCwd":".","command":"true","write":false`
		if full {
			fields = `"relativeCwd":"../outside","command":"true","access":"full"`
		}
		reply := object(decoded(t, []byte(`{"status":"ok","data":{`+commandExecution+`,"operationId":"op","handle":"handle"}}`)))
		s := openCommands(t, commandMethods, []exchange{{
			method:      commandMethods[0],
			operationID: "op",
			body:        "{" + fields + "," + commandExecution + "}",
			reply:       reply,
		}}, nil, level)
		for _, bad := range []string{"", `a\u0000`, strings.Repeat("é", 2049)} {
			raw, err := s.Call(t.Context(), capabilityport.CallParams{
				Name:      name,
				Arguments: []byte(`{"operationId":"op","command":"true","relativeCwd":"` + bad + `","access":"full"}`),
			})
			if err != nil || !strings.Contains(string(raw), `"isError":true`) || len(s.engine.asked) != 0 {
				t.Fatal("invalid cwd reached engine", err)
			}
		}
		raw, err := s.Call(t.Context(), capabilityport.CallParams{
			Name:      name,
			Arguments: []byte(`{"operationId":"op",` + fields + `}`),
		})
		if err != nil || !strings.Contains(string(raw), `"status":"ok"`) || len(s.engine.asked) != 1 {
			t.Fatal(level, err, string(raw))
		}
		if full {
			raw, err = s.Call(t.Context(), capabilityport.CallParams{
				Name:      name,
				Arguments: []byte(`{"operationId":"op",` + fields + `}`),
			})
			if err != nil || !strings.Contains(string(raw), "PROCESS_OUTCOME_UNKNOWN") || len(s.engine.asked) != 1 {
				t.Fatal("duplicate start", string(raw), err)
			}
		}
	}
}

func TestFullJobTools(t *testing.T) {
	methods := []string{"computer.process.start", "computer.process.read", "computer.process.cancel", "computer.process.list", "computer.process.input"}
	const execution = `"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"1"},"callId":"<UUID_1>"`
	const target = `"operationId":"op","handle":"h"`
	const part = target + `,"sequence":0,"text":"abc","close":true`
	for _, tc := range []struct {
		name   string
		method string
		id     string
		args   string
		body   string
		reply  string
		want   string
	}{
		{"computer_shell_list", methods[3], "", "{}", "{" + execution + "}", `"jobs":[{` + target + `,"state":"running","startedAt":"100"}],"more":false`, `"state":"running"`},
		{"computer_shell_input", methods[4], "send", "{" + part + `,"inputOperationId":"send"}`, "{" + part + "," + execution + "}", target + `,"inputOperationId":"send","nextSequence":1,"closed":true`, `"nextSequence":1`},
	} {
		reply, err := document.Decode([]byte(`{"status":"ok","data":{` + execution + "," + tc.reply + "}}"))
		if err != nil {
			t.Fatal(err)
		}
		s := openCommands(t, methods, []exchange{{
			method:      tc.method,
			operationID: tc.id,
			body:        tc.body,
			reply:       object(reply),
		}}, nil, authority.FullCommands)
		raw, err := s.Call(t.Context(), capabilityport.CallParams{
			Name:      tc.name,
			Arguments: []byte(tc.args),
		})
		if err != nil || !strings.Contains(string(raw), tc.want) || len(s.engine.asked) != 1 {
			t.Fatal(tc.name, string(raw), err)
		}
		if tc.id != "" {
			raw, err = s.Call(t.Context(), capabilityport.CallParams{
				Name:      tc.name,
				Arguments: []byte(tc.args),
			})
			if err != nil || !strings.Contains(string(raw), "PROCESS_OUTCOME_UNKNOWN") || len(s.engine.asked) != 1 {
				t.Fatal("duplicate input", string(raw), err)
			}
		}
		restricted := openCommands(t, methods, nil, nil, authority.WorkspaceCommands)
		raw, err = restricted.Call(t.Context(), capabilityport.CallParams{
			Name:      tc.name,
			Arguments: []byte(tc.args),
		})
		if err != nil || !strings.Contains(string(raw), "only where Commands are set to Full access") || len(restricted.engine.asked) != 0 {
			t.Fatal("served to Workspace", tc.name, string(raw), err)
		}
	}
}

func TestFullCancelLostResponseIsNeverResent(t *testing.T) {
	methods := []string{"computer.process.start", "computer.process.read", "computer.process.cancel", "computer.process.list", "computer.process.input"}
	s := openCommands(t, methods, []exchange{{err: context.DeadlineExceeded}}, nil, authority.FullCommands)
	s.engine.anything = true
	for i, id := range []string{"cancel", "cancel", "another"} {
		raw, err := s.Call(t.Context(), capabilityport.CallParams{
			Name:      "computer_shell_cancel",
			Arguments: []byte(`{"operationId":"op","handle":"h","cancelOperationId":"` + id + `"}`),
		})
		if err != nil || len(s.engine.asked) != 1 || !strings.Contains(string(raw), `"status":"unknown"`) || i > 0 && !strings.Contains(string(raw), "PROCESS_OUTCOME_UNKNOWN") {
			t.Fatal(id, string(raw), err, s.engine.asked)
		}
	}
}
