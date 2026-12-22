package filesystem

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

// Digester implements the active JSON.stringify fingerprint, including raw
// Unicode/HTML and ordered edits, and the size of a connector request. It owns
// no authority, state or native IO.
type Digester struct{}

// A connector request as its size limit counts it: encoding/json's form, so
// HTML characters cost their escapes, unlike in the fingerprint.
type requestRecord struct {
	WorkspaceID string `json:"WorkspaceID"`
	Operation   any    `json:"Operation"`
}
type writeRecord struct {
	RelativePath   string  `json:"RelativePath"`
	Content        string  `json:"Content"`
	ExpectedSHA256 *string `json:"ExpectedSHA256"`
}
type editRecord struct {
	RelativePath   string           `json:"RelativePath"`
	Edits          []textEditRecord `json:"Edits"`
	ExpectedSHA256 string           `json:"ExpectedSHA256"`
}
type textEditRecord struct {
	OldText string `json:"OldText"`
	NewText string `json:"NewText"`
}
type removeRecord struct {
	RelativePath   string `json:"RelativePath"`
	ExpectedSHA256 string `json:"ExpectedSHA256"`
}

// RequestSize is the encoded length of one write, edit or remove request.
func (Digester) RequestSize(input client.MutationDigestInput) (int, error) {
	raw, err := requestBytes(input)
	return len(raw), err
}

func requestBytes(input client.MutationDigestInput) ([]byte, error) {
	record := requestRecord{WorkspaceID: input.WorkspaceID}
	switch v := input.Operation.(type) {
	case mutation.Write:
		record.Operation = writeRecord{RelativePath: v.RelativePath, Content: v.Content, ExpectedSHA256: v.ExpectedSHA256}
	case mutation.Edit:
		var edits []textEditRecord
		if v.Edits != nil {
			edits = make([]textEditRecord, len(v.Edits))
		}
		for i, e := range v.Edits {
			edits[i] = textEditRecord{OldText: e.OldText, NewText: e.NewText}
		}
		record.Operation = editRecord{RelativePath: v.RelativePath, Edits: edits, ExpectedSHA256: v.ExpectedSHA256}
	case mutation.Remove:
		record.Operation = removeRecord{RelativePath: v.RelativePath, ExpectedSHA256: v.ExpectedSHA256}
	default:
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	return json.Marshal(record)
}

func (Digester) Digest(input client.MutationDigestInput) (string, error) {
	if !mutation.Identifier(input.WorkspaceID, 160) || mutation.ValidateInput(input.Operation) != nil {
		return "", refusal("WORKSPACE_INVALID_REQUEST")
	}
	var b strings.Builder
	b.WriteByte('[')
	quoteJS(&b, input.WorkspaceID)
	b.WriteByte(',')
	quoteJS(&b, "workspace."+string(input.Operation.Kind()))
	b.WriteByte(',')
	quoteJS(&b, input.Operation.Path())
	b.WriteByte(',')
	switch v := input.Operation.(type) {
	case mutation.Scratch:
		quoteJS(&b, v.Binding.RunID)
		for _, value := range []string{v.Binding.Root, v.Binding.RootIdentity.Device, v.Binding.RootIdentity.Inode, v.Binding.ExpectedInventory} {
			b.WriteByte(',')
			quoteJS(&b, value)
		}
	case mutation.Write:
		if v.ExpectedSHA256 == nil {
			b.WriteString("null")
		} else {
			quoteJS(&b, *v.ExpectedSHA256)
		}
		b.WriteByte(',')
		quoteJS(&b, v.Content)
	case mutation.Edit:
		quoteJS(&b, v.ExpectedSHA256)
		b.WriteString(",[")
		for i, e := range v.Edits {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteByte('[')
			quoteJS(&b, e.OldText)
			b.WriteByte(',')
			quoteJS(&b, e.NewText)
			b.WriteByte(']')
		}
		b.WriteByte(']')
	case mutation.Remove:
		quoteJS(&b, v.ExpectedSHA256)
	}
	b.WriteByte(']')
	return payloadHash([]byte(b.String())), nil
}
func payloadHash(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func quoteJS(b *strings.Builder, text string) {
	const digits = "0123456789abcdef"
	b.WriteByte('"')
	for _, r := range text {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 32 {
				b.WriteString(`\u00`)
				b.WriteByte(digits[r>>4])
				b.WriteByte(digits[r&15])
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}
