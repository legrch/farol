package publication

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The execution policy of an agent's work: it writes inside its folder and asks
// nobody.
const (
	AgentSandbox  = "workspace-write"
	AgentApproval = "never"
)

// Candidate is one project that an agent may be started in now. It is an
// observation, not a permission.
type Candidate struct {
	Binding task.Binding
	Program codex.Probed
	Socket  string
	// Server is the one that was proven to listen at Socket. It is no part of ID.
	Server                             codex.ServerIdentity
	HostGeneration, ComputerGeneration uint64
	ExpiresAt                          time.Time
}

// ID names the choice: the binding, without the device and inode of its folders,
// and the execution policy. Each field stands behind its own length.
func (c Candidate) ID() string {
	b := c.Binding
	text := []byte("farol-agent-project/1\n")
	for _, field := range []string{string(b.Provider), b.ProfileID, b.HostID, b.ProjectID, b.WorkspaceID,
		b.Project.Path, b.Project.GitCommonDirectory, b.Writer.Path, b.Writer.GitCommonDirectory,
		b.ModelAlias, b.Model, b.Effort, b.ConfigDigest, AgentSandbox, AgentApproval} {
		text = strconv.AppendInt(text, int64(len(field)), 10)
		text = append(append(text, ':'), field...)
	}
	sum := sha256.Sum256(text)
	return "p-" + hex.EncodeToString(sum[:])
}
