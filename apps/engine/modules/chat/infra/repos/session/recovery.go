package session

import (
	"context"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Recovery keeps what the last start concluded about the execution fence, for
// diagnostics only: nothing reads it to decide. The name, the bytes and the
// modes are those the desktop app wrote.
type Recovery struct {
	directory string
}

var _ repoport.ContextRecoveries = Recovery{}

// NewRecovery keeps the record in the profile's state directory.
func NewRecovery(directory string) Recovery {
	return Recovery{directory: directory}
}

// PutRecovery replaces the record of the start before.
func (r Recovery) PutRecovery(_ context.Context, recovery repoport.Recovery) error {
	record := codec.Object{
		{
			Name:  "schema",
			Value: float64(1),
		},
		{
			Name:  "at",
			Value: recovery.At.UTC().Format("2006-01-02T15:04:05.000Z07:00"),
		},
		{
			Name:  "status",
			Value: recovery.Status,
		},
	}
	if recovery.Code != "" {
		record = append(record, codec.Member{
			Name:  "code",
			Value: recovery.Code,
		})
	}
	if recovery.Unresolved != nil {
		record = append(record, codec.Member{
			Name:  "unresolved",
			Value: float64(*recovery.Unresolved),
		})
	}
	if recovery.Held != nil {
		record = append(record, codec.Member{
			Name:  "held",
			Value: *recovery.Held,
		})
	}
	if err := os.MkdirAll(r.directory, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.directory, "summary-fence-recovery.json"), append(session.Encode(record), '\n'), 0o600)
}
