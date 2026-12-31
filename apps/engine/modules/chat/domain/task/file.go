package task

import (
	"bytes"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// The budget of what one task discloses.
const (
	MaxFiles      = 4
	MaxFileBytes  = 10 << 20
	MaxTotalBytes = 20 << 20
)

// File is the private copy of one selected file.
type File struct {
	Name, MIME string
	Bytes      int64
	SHA256     string
	Path       string
}

// Selection refuses no file, too many, or one named twice.
func Selection(paths []string) error {
	if len(paths) == 0 || len(paths) > MaxFiles {
		return domain.ErrAttachmentSelection
	}
	sorted := slices.Sorted(slices.Values(paths))
	if len(slices.Compact(sorted)) != len(paths) {
		return domain.ErrAttachmentSelection
	}
	return nil
}

// MIME is the type of a file that may be attached: an image or a PDF by its
// first bytes, else text by its name and only while it is UTF-8 without a NUL.
func MIME(name string, data []byte) (string, error) {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", nil
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "image/jpeg", nil
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp", nil
	case bytes.HasPrefix(data, []byte("%PDF-")):
		return "application/pdf", nil
	}
	// A name that is only a dot and a word has no extension.
	extension := ""
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		extension = strings.ToLower(name[dot:])
	}
	text := extension == ".txt"
	if !text && extension != ".md" && extension != ".markdown" || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", domain.ErrAttachmentType
	}
	if text {
		return "text/plain", nil
	}
	return "text/markdown", nil
}
