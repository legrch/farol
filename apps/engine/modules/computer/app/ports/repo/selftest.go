package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type SelfTestAdmission struct {
	Status MutationAdmissionStatus
	Record *mutation.SelfTestState
}

// SelfTestRepository stores the parent before any child effect or renewal.
// Existing records are observation only; neither absence nor a result grants
// authority to access a workspace or execute a replacement attempt.
type SelfTestRepository interface {
	AdmitSelfTest(context.Context, *mutation.SelfTestState) (SelfTestAdmission, error)
	LoadSelfTest(context.Context, mutation.SelfTestBinding) (*mutation.SelfTestState, error)
	SaveSelfTest(context.Context, *mutation.SelfTestState) error
}

type SelfTestHistoryEntry struct {
	Binding mutation.SelfTestBinding
	Phase   mutation.Phase
}

// Inventory is observation only. It neither settles a record nor authorizes a
// start; callers must separately check current disclosure authority.
type SelfTestHistoryRepository interface {
	ListSelfTests(context.Context, string, string, string) ([]SelfTestHistoryEntry, error)
}

type SelfTestMarkerAdmission struct {
	Status MutationAdmissionStatus
	Record *mutation.SelfTestMarker
}

// All marker transitions are one-shot writes by the existing journal owner.
// Existing records never grant permission to repeat their original operation.
// Admission excludes other unresolved markers and original tests in the same
// workspace under the same writer lock. Authority is independently required.
type SelfTestMarkerRepository interface {
	AdmitSelfTestMarker(context.Context, *mutation.SelfTestMarker) (SelfTestMarkerAdmission, error)
	LoadSelfTestMarker(context.Context, mutation.SelfTestBinding) (*mutation.SelfTestMarker, error)
}

type SelfTestMarkerHistoryEntry struct {
	Binding mutation.SelfTestBinding
	Phase   mutation.SelfTestMarkerPhase
}

// The inventory must be complete and cannot mutate or settle a marker.
type SelfTestMarkerHistoryRepository interface {
	ListSelfTestMarkers(context.Context, string, string, string) ([]SelfTestMarkerHistoryEntry, error)
}
