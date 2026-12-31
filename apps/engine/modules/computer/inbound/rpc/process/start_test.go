package process

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestStartRefusesWhatItDidByHand(t *testing.T) {
	for name, change := range map[string]func() (string, string){
		"absolute": func() (string, string) { return "/work", private },
		"above":    func() (string, string) { return "../work", private },
		"nul":      func() (string, string) { return ".", private + "\x00" },
	} {
		r, body := route(t), startBody()
		body.RelativeCwd, body.Command = change()
		out, err := r.call(t, t.Context(), "computer.process.start", "operation", encoded(t, body))
		if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || r.built != 0 || r.checked != 0 {
			t.Fatal(name, out, err)
		}
	}
}

func TestOnlyFullCanOmitWorkspaceOrLeaveIt(t *testing.T) {
	for _, cwd := range []string{".", "/tmp", "../outside"} {
		for _, commands := range []authority.Commands{authority.WorkspaceCommands, authority.FullCommands} {
			r := routeWith(t, slotStub{commands: commands})
			body := startBody()
			body.WorkspaceId = nil
			if commands == authority.FullCommands {
				body.Access, body.Write = new("full"), nil
			}
			body.RelativeCwd = cwd
			out, err := r.call(t, t.Context(), "computer.process.start", "operation", encoded(t, body))
			if err != nil || out.Status != "refused" || (r.checked == 1) != (commands == authority.FullCommands) {
				t.Fatal(commands, cwd, err, out)
			}
		}
	}
}

func TestStartRefusesStaleAccessBeforeAdmission(t *testing.T) {
	for _, test := range []struct {
		commands authority.Commands
		access   *string
		write    *bool
	}{
		{authority.FullCommands, nil, new(false)},
		{authority.FullCommands, nil, new(true)},
		{authority.FullCommands, nil, nil},
		{authority.FullCommands, new("full"), new(false)},
		{authority.WorkspaceCommands, new("full"), nil},
		{authority.WorkspaceCommands, new("full"), new(true)},
	} {
		r := routeWith(t, slotStub{commands: test.commands})
		body := startBody()
		body.Access, body.Write = test.access, test.write
		out, err := r.call(t, t.Context(), "computer.process.start", "operation", encoded(t, body))
		if err != nil || out.Status != "refused" || out.Code != "PROCESS_ACCESS_MISMATCH" || r.checked != 0 || r.built != 0 {
			t.Fatal("stale command reached owner", out, err)
		}
	}
}
