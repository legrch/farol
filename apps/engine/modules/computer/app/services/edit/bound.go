package edit

import (
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

const (
	pathBytes    = 4096
	textBytes    = 256 * 1024
	requestBytes = 512 * 1024
	// editTexts is how many texts one edit may change. The mutation itself takes
	// more (mutation.MaxEdits), from a connector.
	editTexts = 128
	// publicationFrame is what a request spends on its publication beside the
	// publication's own values, which need no escaping, as shaped requires: 128
	// bytes for its name, the names of its fields, their quotes and a separator,
	// less the 14 bytes of the "Operation" wrapper that RequestSize counts and a
	// request does not have.
	publicationFrame = 128 - 14
)

// shaped reports an edit whose every part keeps its form and its own bound. It
// is judged before the ledger is asked; whether the edit makes sense is judged
// only once the operation ID is admitted.
func (e *Edits) shaped(operation string, in capability.EditInput) bool {
	edit := in.Operation
	if !e.d.Valid(operation) || !e.d.Valid(in.WorkspaceID) || !e.published(in.Authority) || !bounded(edit.RelativePath, 1, pathBytes) ||
		!mutation.SHA256(edit.ExpectedSHA256) || len(edit.Edits) < 1 || len(edit.Edits) > editTexts {
		return false
	}
	for _, text := range edit.Edits {
		if !bounded(text.OldText, 1, textBytes) || !bounded(text.NewText, 0, textBytes) {
			return false
		}
	}
	return true
}

func (e *Edits) published(p connector.Publication) bool {
	return decimal(p.Fence) && decimal(p.StoreRevision) && decimal(p.SettingsRevision) && decimal(p.Generation) &&
		mutation.SHA256(p.ApprovalDigest) && e.d.Valid(p.PublishOperationID)
}

func bounded(text string, least, most int) bool { return len(text) >= least && len(text) <= most }

func decimal(text string) bool {
	n, err := strconv.ParseUint(text, 10, 64)
	return err == nil && strconv.FormatUint(n, 10) == text
}

// bound judges the encoded size of the whole request, its publication included,
// and reads the Computer generation it is made for.
func (e *Edits) bound(in capability.EditInput) (uint64, error) {
	size, err := e.d.Sizes().RequestSize(client.MutationDigestInput{WorkspaceID: in.WorkspaceID, Operation: in.Operation})
	if err != nil || size+publicationSize(in.Authority) > requestBytes {
		return 0, invalid()
	}
	generation, err := strconv.ParseUint(in.Authority.Generation, 10, 64)
	if err != nil || generation > mutation.MaxSafeInteger {
		return 0, invalid()
	}
	return generation, nil
}

// publicationSize is the encoded size of a publication.
func publicationSize(p connector.Publication) int {
	return publicationFrame + len(p.Fence) + len(p.StoreRevision) + len(p.SettingsRevision) + len(p.Generation) + len(p.ApprovalDigest) + len(p.PublishOperationID)
}

// validate judges the edit itself.
func validate(in capability.EditInput) error {
	if !mutation.Identifier(in.WorkspaceID, 120) {
		return invalid()
	}
	return mutation.ValidateInput(in.Operation)
}
