package codex

import (
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
)

// Selection is supplied by the trusted composition from the current selected
// route and qualified host schema. Paths are never discovered by this adapter.
// Its trusted handoff schema digest covers create/status/steer, but does not
// identify an account or qualify the independent descending-history follow-up.
type Selection struct {
	// FullShell comes only from the joined Computer approval. Its zero value
	// permits observation and stopping, never a new command or turn.
	// It is live authority and must never be restored from a saved record.
	FullShell bool `json:"-"`
	// Server is the one this selection was made over. It is live authority like
	// FullShell, and only stored work is read without regard to it.
	Server            codex.ServerIdentity `json:"-"`
	Binding           task.Binding
	ExecutablePath    string
	ExecutableSHA256  string
	SocketPath        string
	ExpectedCodexHome string
	ScratchRoot       string
	Protocol          string
	SchemaSHA256      string
	Sandbox           string
	ApprovalPolicy    string
	GrantedAt         time.Time
	ExpiresAt         time.Time
	// ScratchDevice and ScratchInode name the directory whose scratch owner
	// qualified ScratchRoot. Both zero means composition qualified none.
	ScratchDevice uint64
	ScratchInode  uint64
	// StopOnly is a selection over which a turn is only looked at and
	// interrupted: nothing starts or steers a turn, and no item of one is read.
	// Only such a selection is verified without its folders, and qualified without
	// its model and project.
	StopOnly bool
}

func (s Selection) valid() bool {
	return s.Binding.Valid() && s.Binding.Provider == task.Codex && codex.Identifier(s.Binding.ProjectID) &&
		filesystemclient.Canonical(s.ExecutablePath) && digest.Valid(s.ExecutableSHA256) && filesystemclient.Canonical(s.SocketPath) &&
		filesystemclient.Canonical(s.ExpectedCodexHome) && filesystemclient.Canonical(s.ScratchRoot) &&
		filesystemclient.Canonical(s.Binding.Project.Path) && filesystemclient.Canonical(s.Binding.Writer.Path) && filesystemclient.Canonical(s.Binding.Project.GitCommonDirectory) &&
		s.Protocol == "codex-app-server/v2" && digest.Valid(s.SchemaSHA256) &&
		(s.Sandbox == "read-only" || s.Sandbox == "workspace-write") &&
		(s.ApprovalPolicy == "never" || s.ApprovalPolicy == "on-request" || s.ApprovalPolicy == "on-failure" || s.ApprovalPolicy == "untrusted") &&
		!s.GrantedAt.IsZero() && s.ExpiresAt.After(s.GrantedAt) && s.ExpiresAt.Sub(s.GrantedAt) <= 12*time.Hour &&
		token(s.Binding.Model, 120) && (s.Binding.Effort == "" || token(s.Binding.Effort, 40))
}
func token(s string, limit int) bool {
	if !task.Text(s, limit) {
		return false
	}
	for _, r := range s {
		if r <= 32 || r == 127 {
			return false
		}
	}
	return true
}
func modelName(s string) bool {
	if !token(s, 120) {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_./-", r))
	}) < 0
}
