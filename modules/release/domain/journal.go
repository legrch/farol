package domain

// JournalDirectory is measured descriptor identity, not a path or authority.
type JournalDirectory struct {
	Device       string
	Inode        string
	ParentDevice string
	ParentInode  string
}

// JournalView reports a stable physical read only. Nil Value is confirmed
// absence at that observation; it does not settle retained uncertainty. Revision
// is an opaque CAS witness, never durable-success, helper-exit or startup proof.
type JournalView struct {
	Value    *Journal
	Revision string
}

type JournalCode string

func (c JournalCode) Error() string { return string(c) }

const (
	JournalInvalid     JournalCode = "UPDATE_JOURNAL_INPUT_INVALID"
	JournalPathInvalid JournalCode = "UPDATE_JOURNAL_PATH_INVALID"
	JournalUnavailable JournalCode = "UPDATE_JOURNAL_UNAVAILABLE"
	JournalChanged     JournalCode = "UPDATE_JOURNAL_CHANGED"
	JournalConflict    JournalCode = "UPDATE_JOURNAL_CONFLICT"
	JournalUnproven    JournalCode = "UPDATE_JOURNAL_ADMISSION_UNPROVEN"
	JournalCancelled   JournalCode = "UPDATE_JOURNAL_CANCELLED_BEFORE_WRITE"
	JournalClosed      JournalCode = "UPDATE_JOURNAL_CLOSED"
	JournalUnknown     JournalCode = "UPDATE_JOURNAL_PERSISTENCE_UNKNOWN"
)
