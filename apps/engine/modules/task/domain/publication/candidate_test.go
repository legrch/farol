package publication

import (
	"regexp"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCandidateIDNamesTheChoice(t *testing.T) {
	root := task.Root{
		Path:               "/work/repo",
		Device:             "1",
		Inode:              "2",
		GitCommonDirectory: "/work/repo/.git",
	}
	fit := Candidate{Binding: task.Binding{
		Provider:     task.Codex,
		ProfileID:    "profile",
		HostID:       "host",
		ProjectID:    "project",
		WorkspaceID:  "work",
		Project:      root,
		Writer:       root,
		ModelAlias:   "default",
		Model:        "model",
		Effort:       "high",
		ConfigDigest: "digest",
	}}
	id := fit.ID()
	if !regexp.MustCompile(`^p-[0-9a-f]{64}$`).MatchString(id) {
		t.Fatal(id)
	}
	renumbered := fit
	renumbered.Binding.Project.Device, renumbered.Binding.Project.Inode = "3", "4"
	renumbered.Binding.Writer.Device, renumbered.Binding.Writer.Inode = "5", "6"
	renumbered.Socket, renumbered.HostGeneration, renumbered.ComputerGeneration = "/socket", 7, 8
	if renumbered.ID() != id {
		t.Fatal("renumbered")
	}
	seen := map[string]string{id: "fit"}
	for name, change := range map[string]func(*task.Binding){
		"provider": func(b *task.Binding) { b.Provider = task.Claude },
		"profile":  func(b *task.Binding) { b.ProfileID = "other" },
		"host":     func(b *task.Binding) { b.HostID = "other" },
		"project":  func(b *task.Binding) { b.ProjectID = "other" },
		"folder": func(b *task.Binding) {
			b.Project.Path, b.Writer.Path = "/work/other", "/work/other"
		},
		"history":   func(b *task.Binding) { b.Project.GitCommonDirectory = "/work/other/.git" },
		"writer":    func(b *task.Binding) { b.Writer.Path = "/work/other" },
		"workspace": func(b *task.Binding) { b.WorkspaceID = "other" },
		"alias":     func(b *task.Binding) { b.ModelAlias = "other" },
		"model":     func(b *task.Binding) { b.Model = "other" },
		"effort":    func(b *task.Binding) { b.Effort = "low" },
		"no effort": func(b *task.Binding) { b.Effort = "" },
		"config":    func(b *task.Binding) { b.ConfigDigest = "other" },
		"neighbors": func(b *task.Binding) { b.ProjectID, b.WorkspaceID = "projectw", "ork" },
		"separator": func(b *task.Binding) { b.Model, b.Effort = "model4:high", "" },
	} {
		other := fit
		change(&other.Binding)
		if was, known := seen[other.ID()]; known {
			t.Error(name, "has the ID of", was)
		}
		seen[other.ID()] = name
	}
}

// The identity of the proven server is no part of the choice: a restarted server
// keeps the row's name.
func TestCandidateIDKeepsOverAnotherServer(t *testing.T) {
	c := Candidate{Binding: task.Binding{ProjectID: "project"}}
	id := c.ID()
	c.Server = codex.ServerIdentity{
		Device: 1,
		Inode:  2,
		Made:   3,
	}
	if c.ID() != id {
		t.Fatal("the ID moved with the server")
	}
}
