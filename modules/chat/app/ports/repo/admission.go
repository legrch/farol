package repo

import "context"

// TurnAdmission is the closed answer to admitting one Route B turn. Only
// TurnAdmitted permits its submission.
type TurnAdmission string

const (
	// TurnAdmitted: this call created the record and made it durable.
	TurnAdmitted TurnAdmission = "admitted"
	// TurnReplayed: the turn was admitted before with the same intent.
	TurnReplayed TurnAdmission = "replayed"
	// TurnConflict: the turn was admitted before with another intent.
	TurnConflict TurnAdmission = "conflict"
	// TurnUnknown: a record exists but cannot be read back as one, or this call
	// may have created one and could not make it durable.
	TurnUnknown TurnAdmission = "unknown"
	// TurnUnavailable: this call certainly created nothing.
	TurnUnavailable TurnAdmission = "unavailable"
)

// TurnRelease is the closed answer to forgetting one admitted turn.
type TurnRelease string

const (
	// TurnReleased: there is durably no record.
	TurnReleased TurnRelease = "released"
	// ReleaseUnknown: the record may be gone, without proof that this is durable.
	ReleaseUnknown TurnRelease = "unknown"
	// ReleaseUnavailable: this call certainly removed nothing.
	ReleaseUnavailable TurnRelease = "unavailable"
)

// TurnAdmissionStore is the durable guard against submitting one Route B turn
// twice. It takes digests only: the identity and the intent are canonicalized
// and hashed by the caller, and each is 64 lowercase hexadecimal characters or
// the call is refused as unavailable before any file is touched.
type TurnAdmissionStore interface {
	// Admit records the turn key with its immutable intent, or says what is
	// already recorded. Of concurrent calls for one key, at most one is admitted.
	Admit(ctx context.Context, keySHA256, intentSHA256 string) TurnAdmission
	// Release forgets a turn that provably never reached the provider. It is
	// never called once a submission may have happened.
	Release(ctx context.Context, keySHA256 string) TurnRelease
}
