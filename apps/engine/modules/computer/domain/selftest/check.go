package selftest

// FileInput is the one connector write or edit of a self-test
// fixture file: a write of Content, or an edit of OldText to NewText from
// the file whose digest is ExpectedSHA256.
type FileInput struct {
	WorkspaceID, RelativePath string
	Edit                      bool
	Content                   string
	ExpectedSHA256            string
	OldText, NewText          string
}

// CheckKind is the workspace call one self-test check makes.
type CheckKind string

// The workspace calls a self-test check makes.
const (
	Catalogue CheckKind = "catalogue"
	Bootstrap CheckKind = "bootstrap"
	List      CheckKind = "list"
	Search    CheckKind = "search"
	Read      CheckKind = "read"
)
