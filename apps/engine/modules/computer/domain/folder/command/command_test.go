package command

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestCommandBindsWorkspaceModeAndDirectory(t *testing.T) {
	in := process.ShellInput{WorkspaceID: "work", RelativeCwd: "."}
	cmd, ok := New(in, false)
	seal := process.Seal{WorkspaceID: "work", Root: "/root", Cwd: "/root"}
	if !ok || !cmd.Scratch("work") || cmd.Scratch("other") || !cmd.Matches(seal) {
		t.Fatal("wrong scratch binding")
	}
	in.RelativeCwd = "sub"
	cmd, ok = New(in, false)
	if !ok || cmd.Scratch("work") || cmd.Matches(seal) {
		t.Fatal("ignored subdirectory")
	}
	seal.Cwd += "/sub"
	if !cmd.Matches(seal) {
		t.Fatal("matching launch refused")
	}
	for _, change := range []func(*process.Seal){
		func(s *process.Seal) { s.WorkspaceID = "other" },
		func(s *process.Seal) { s.Full = true },
		func(s *process.Seal) { s.Write = true },
	} {
		other := seal
		change(&other)
		if cmd.Matches(other) {
			t.Fatal("accepted a different launch")
		}
	}
}

func TestCommandChecksInputBeforeSelection(t *testing.T) {
	for _, in := range []process.ShellInput{
		{RelativeCwd: "../other"},
		{RelativeCwd: ".", Command: "a\x00b"},
		{RelativeCwd: ".", KeepStdinOpen: true},
	} {
		if _, ok := New(in, false); ok {
			t.Fatal("accepted invalid workspace input")
		}
	}
	in := process.ShellInput{RelativeCwd: "/outside", KeepStdinOpen: true}
	cmd, ok := New(in, true)
	if !ok || !cmd.Input().Write || !cmd.Matches(process.Seal{Full: true, Write: true}) {
		t.Fatal("Full mode lost write access or required a workspace root")
	}
	in.Stdin = "input"
	if _, ok := New(in, true); ok {
		t.Fatal("accepted two input sources")
	}
}
