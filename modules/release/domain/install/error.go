// Package install holds the pure rules of the install swap: release manifest
// and staged build admission, the process inventory, the move outcome, the
// custody record and the retained profile evidence. Every refusal is an Error
// whose text is its code, exactly as the command writes it to diagnostics.
package install

// Code is a refusal or outcome code of the install swap.
type Code string

const (
	PlatformUnsupported       Code = "INSTALL_PLATFORM_UNSUPPORTED"
	IdentityUnavailable       Code = "INSTALL_IDENTITY_UNAVAILABLE"
	TargetBackendRequired     Code = "INSTALL_TARGET_BACKEND_REQUIRED"
	PrivateDirectoryInvalid   Code = "INSTALL_PRIVATE_DIRECTORY_INVALID"
	ManifestInvalid           Code = "INSTALL_MANIFEST_INVALID"
	DirectoryUnavailable      Code = "INSTALL_DIRECTORY_UNAVAILABLE"
	FilesystemMismatch        Code = "INSTALL_FILESYSTEM_MISMATCH"
	StagedTreeInvalid         Code = "INSTALL_STAGED_TREE_INVALID"
	StagedTreeChanged         Code = "INSTALL_STAGED_TREE_CHANGED"
	SignatureInvalid          Code = "INSTALL_SIGNATURE_INVALID"
	CustodyUnavailable        Code = "INSTALL_CUSTODY_UNAVAILABLE"
	CustodyOutcomeUnknown     Code = "INSTALL_CUSTODY_OUTCOME_UNKNOWN"
	Busy                      Code = "INSTALL_BUSY"
	PreviousOutcomeUnknown    Code = "INSTALL_PREVIOUS_OUTCOME_UNKNOWN"
	SlotUnavailable           Code = "INSTALL_SLOT_UNAVAILABLE"
	OccupiedSlotUnsupported   Code = "INSTALL_OCCUPIED_SLOT_UNSUPPORTED"
	FreshStateUnconfirmed     Code = "INSTALL_FRESH_STATE_UNCONFIRMED"
	ProcessObservationUnknown Code = "INSTALL_PROCESS_OBSERVATION_UNKNOWN"
	ProductionStillRunning    Code = "INSTALL_PRODUCTION_STILL_RUNNING"
	SwapUnavailable           Code = "INSTALL_SWAP_UNAVAILABLE"
	RefusalRecordUnknown      Code = "INSTALL_REFUSAL_RECORD_UNKNOWN"
	ResultUnknown             Code = "INSTALL_RESULT_UNKNOWN"
	CompletionRecordUnknown   Code = "INSTALL_COMPLETION_RECORD_UNKNOWN"
)

// Error is a refusal or outcome of the install swap. Its text is the code.
type Error struct{ Code Code }

func (e *Error) Error() string { return string(e.Code) }

// New returns the Error for code.
func New(code Code) error { return &Error{Code: code} }

// Identity is a directory's device and inode in canonical decimal.
type Identity struct{ Device, Inode string }
