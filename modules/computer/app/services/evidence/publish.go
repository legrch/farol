package evidence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/modules/computer/domain/audit"
	"github.com/legrch/farol/modules/computer/domain/evidence"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// codeFailed is the one code of a report that did not reach its file.
const codeFailed = "SUPPORT_EXPORT_FAILED"

// PublishCommand is the file the owner chose, what only the desktop knows of
// itself and its part of the operations log: the name it records under, the
// counts of what it could not record and the operations it has under way.
type PublishCommand struct {
	Target   string
	Facts    evidence.Facts
	Writer   string
	Counters audit.Counters
	Active   []string
}

// PublishResult names the written file and its bytes.
type PublishResult struct {
	FileName string
	Bytes    uint32
	SHA256   string
}

// Publish builds the report and writes it once.
func (s *Service) Publish(ctx context.Context, cmd PublishCommand) (*PublishResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, failure.New(failure.Refused, codeFailed)
	}
	var settings evidence.Settings
	var err error
	if settings.Document, settings.Code, err = s.Settings.Shown(ctx); err != nil {
		settings = evidence.Settings{Code: evidence.CodeSettingsUnread}
	}
	content, err := evidence.Report(cmd.Facts, s.operations(ctx, cmd, settings.Labels()), settings)
	if err != nil {
		return nil, err
	}
	name, err := s.Files.Replace(ctx, cmd.Target, content)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(content)
	return &PublishResult{FileName: name, Bytes: uint32(len(content)), SHA256: hex.EncodeToString(sum[:])}, nil
}

// operations is the log beside the desktop's own counts. A log that cannot be
// read leaves a report that says its read is incomplete.
func (s *Service) operations(ctx context.Context, cmd PublishCommand, labels []audit.Label) *evidence.Operations {
	read, err := s.Log.Retained(ctx, cmd.Writer, labels)
	out := &evidence.Operations{Entries: read.Entries, Counters: read.Counters, Corrupt: read.Corrupt,
		Incomplete: read.Incomplete || err != nil, Active: cmd.Active}
	out.Counters.Add(cmd.Counters)
	return out
}
