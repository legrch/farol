package evidence

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/evidence"
)

// PublishReportCommand is the file the owner chose, what only the desktop knows of
// itself and its part of the operations log: the name it records under, the
// counts of what it could not record and the operations it has under way.
type PublishReportCommand struct {
	Target   string
	Facts    evidence.Facts
	Writer   string
	Counters audit.Counters
	Active   []string
}

// PublishReportResult names the written file and its bytes.
type PublishReportResult struct {
	FileName string
	Bytes    uint32
	SHA256   string
}

// PublishReport builds the report and writes it once. The work has its own goroutine,
// for a folder that does not answer must not hold the caller. At the limit, or
// when the caller leaves, one decision is taken: a write that has not begun to
// put its file in place is given up and publishes nothing any more, and the
// outcome of one that has is unknown.
func (s *Service) PublishReport(ctx context.Context, cmd PublishReportCommand) (*PublishReportResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, failure.New(failure.Refused, codeFailed)
	}
	select {
	case s.writing <- struct{}{}:
	default:
		return nil, failure.New(failure.Refused, codeFailed)
	}
	expired, stop := s.Timers.Timer(answerLimit)
	defer stop()
	working, leave := context.WithCancel(ctx)
	defer leave()
	// The one place of the decision: whoever takes it first has made it.
	decided := make(chan struct{}, 1)
	decide := func() bool {
		select {
		case decided <- struct{}{}:
			return true
		default:
			return false
		}
	}
	type answer struct {
		result *PublishReportResult
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		result, err := s.publish(working, cmd, decide)
		<-s.writing
		done <- answer{result, err}
	}()
	select {
	case got := <-done:
		return got.result, got.err
	case <-expired:
	case <-ctx.Done():
	}
	if decide() {
		return nil, failure.New(failure.Refused, codeFailed)
	}
	select {
	case got := <-done:
		return got.result, got.err
	default:
		return nil, failure.New(failure.Unknown, codeUnknown)
	}
}

// codeFailed is the code of a report that did not reach its file, codeUnknown
// that of one which may have.
const (
	codeFailed  = "SUPPORT_EXPORT_FAILED"
	codeUnknown = "SUPPORT_EXPORT_OUTCOME_UNKNOWN"
)

// answerLimit is how long a publication is waited for. The desktop's request
// ends after 30 seconds and takes the whole connection with it.
const answerLimit = 20 * time.Second

// stalledLimit bounds the publications under way, so that those a folder never
// answers cannot pile up.
const stalledLimit = 4

// publish reads the owners, builds the report and hands it to the writer.
func (s *Service) publish(ctx context.Context, cmd PublishReportCommand, decide func() bool) (*PublishReportResult, error) {
	var settings evidence.Settings
	shown, err := s.Settings.Shown(ctx)
	if err != nil {
		settings = evidence.Settings{Code: evidence.CodeSettingsUnread}
	} else {
		settings.Document, settings.Code = shown.Document, shown.Code
	}
	content, err := evidence.Report(cmd.Facts, s.operations(ctx, cmd, settings.Labels()), settings)
	if err != nil {
		return nil, err
	}
	name, err := s.Files.ReplaceFile(ctx, repoport.ReplaceFileParams{
		Target:  cmd.Target,
		Content: content,
		Publish: decide,
	})
	if err != nil {
		return nil, err
	}
	return &PublishReportResult{
		FileName: name,
		Bytes:    uint32(len(content)),
		SHA256:   digest.Of(content),
	}, nil
}

// operations is the log beside the desktop's own counts. A log that cannot be
// read leaves a report that says its read is incomplete.
func (s *Service) operations(ctx context.Context, cmd PublishReportCommand, labels []audit.Label) *evidence.Operations {
	read, err := s.Log.Retained(ctx, capabilityport.RetainedParams{
		Writer: cmd.Writer,
		Labels: labels,
	})
	out := &evidence.Operations{
		Entries:    read.Entries,
		Counters:   read.Counters,
		Corrupt:    read.Corrupt,
		Incomplete: read.Incomplete || err != nil,
		Active:     cmd.Active,
	}
	out.Counters.Add(cmd.Counters)
	closed := out.Closed()
	return &closed
}

// Unread stands for the log and the settings where no core holds them: a report
// made over it says that neither was read, and keeps the desktop's own counts.
type Unread struct{}

var errUnread = errors.New("support_owner_unread")

// Retained reads no log.
func (Unread) Retained(context.Context, capabilityport.RetainedParams) (audit.Read, error) {
	return audit.Read{}, errUnread
}

// Shown reads no settings.
func (Unread) Shown(context.Context) (*peerport.ShownResult, error) {
	return nil, errUnread
}
