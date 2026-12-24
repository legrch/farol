package session

import (
	"context"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	policyChanged       = Code("CONTEXT_PUBLICATION_POLICY_CHANGED")
	operationConflict   = Code("CONTEXT_PUBLICATION_OPERATION_CONFLICT")
	operationMismatch   = Code("CONTEXT_PUBLICATION_OPERATION_MISMATCH")
	outcomeUnknown      = Code("CONTEXT_PUBLICATION_OUTCOME_UNKNOWN")
	publicationConflict = Code("CONTEXT_PUBLICATION_CHECKPOINT_CONFLICT")
	publicationID       = Code("CONTEXT_PUBLICATION_ID_INVALID")
	ownerChanged        = Code("CONTEXT_PUBLICATION_OWNER_CHANGED")
	sessionChanged      = Code("CONTEXT_PUBLICATION_SESSION_CHANGED")
	sourceChanged       = Code("CONTEXT_PUBLICATION_SOURCE_CHANGED")
	admissionChanged    = Code("CONTEXT_PUBLICATION_ADMISSION_CHANGED")
	sourceRetained      = Code("CONTEXT_PUBLICATION_SOURCE_RETAINED")
)

// Standing is what the store can prove about one publication.
type Standing string

const (
	Absent    Standing = "absent"
	Published Standing = "published"
	Unproven  Standing = "outcome_unknown"
)

// Observation is a publication as observed. Request is nil when only other
// records say the operation was admitted.
type Observation struct {
	Standing Standing
	Request  *Publication
	SHA256   string
}

type intent struct {
	request Publication
	sha     string
}

func (s *Store) intent(path string, binding session.Binding) (intent, bool, error) {
	return record(s, path, s.limits.PublicationClass(), func(value any) (intent, error) {
		request, sha, err := DecodePublication(value, binding, s.limits.Content)
		return intent{request, sha}, err
	})
}

// publications reads every publication intent of a context.
func (s *Store) publications(binding session.Binding) ([]Publication, error) {
	directory := s.layout.Checkpoints(binding)
	entries, err := names(directory)
	if err != nil {
		return nil, err
	}
	var out []Publication
	for _, name := range entries {
		if !prefixed(name, "publication-") {
			continue
		}
		original, found, err := s.intent(filepath.Join(directory, name), binding)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, original.request)
		}
	}
	return out, nil
}

// Publish writes the durable intent and then the checkpoint, only while the
// lease, session, source and admission it was asked under still hold. Once the
// intent may be written every failure is unproven; a repeated call only
// observes.
func (s *Store) Publish(ctx context.Context, candidate Publication, grant session.Grant) (Observation, error) {
	var none Observation
	if err := begin(ctx); err != nil {
		return none, err
	}
	request, err := CheckPublication(candidate.Value(), s.limits.Content)
	if err != nil {
		return none, refused(err)
	}
	if request.Expected.Policy != s.limits.Policy() {
		return none, refused(policyChanged)
	}
	data, sha, err := EncodePublication(request, s.limits.Content)
	if err != nil {
		return none, refused(err)
	}
	class := s.limits.PublicationClass()
	if len(data) > class.Maximum {
		return none, refused(Code(class.Oversized))
	}
	binding, operation := request.Checkpoint.Binding, request.Checkpoint.OperationID
	defer s.owner(binding)()
	if err := s.directory(s.layout.Checkpoints(binding)); err != nil {
		return none, err
	}
	path := s.layout.Publication(binding, operation)
	original, found, err := s.intent(path, binding)
	if err != nil {
		return none, err
	}
	if found {
		if original.sha != sha || !same(original.request, request) {
			return none, refused(operationConflict)
		}
		observed, err := s.observe(binding, operation)
		if err != nil || observed.Standing == Published {
			return observed, err
		}
		return none, unproven(outcomeUnknown)
	}
	owns := func() error { return s.owns(request, grant) }
	if err := owns(); err != nil {
		return none, err
	}
	file := Keyed(s.layout.Checkpoints(binding), request.Checkpoint.CheckpointID)
	previous, found, err := s.checkpointFile(file, binding)
	if err != nil {
		return none, err
	}
	if found && !same(previous, request.Checkpoint) {
		return none, refused(checkpointConflict)
	}
	// From the attempt on the intent, the outcome is uncertain: the durable
	// request is never overwritten or completed blindly.
	observed, err := s.publish(path, data, file, request, owns)
	if err != nil {
		return none, failureOf(outcomeUnknown, err)
	}
	return observed, nil
}

func (s *Store) publish(path string, data []byte, file string, request Publication, owns func() error) (Observation, error) {
	var none Observation
	binding, checkpoint := request.Checkpoint.Binding, request.Checkpoint
	admitted, err := s.create(path, s.limits.PublicationClass(), data, owns)
	if err != nil {
		return none, err
	}
	if !admitted {
		return none, operationConflict
	}
	if err := s.createCheckpoint(file, checkpoint, owns); err != nil {
		return none, err
	}
	if err := owns(); err != nil {
		return none, err
	}
	observed, err := s.observe(binding, checkpoint.OperationID)
	if err != nil {
		return none, err
	}
	if observed.Standing != Published {
		return none, outcomeUnknown
	}
	return observed, s.prune(binding, checkpoint.CheckpointID)
}

// owns requires everything a publication was admitted under.
func (s *Store) owns(request Publication, grant session.Grant) error {
	checkpoint, expected := request.Checkpoint, request.Expected
	binding := checkpoint.Binding
	if err := s.assert(binding, &grant); err != nil {
		return err
	}
	lease, found, err := s.held(binding)
	if err != nil {
		return err
	}
	if !found || lease.ProcessID != s.processID || lease.ProcessInstanceID != s.instance {
		return refused(ownerChanged)
	}
	current, found, err := s.load(binding)
	if err != nil {
		return err
	}
	source := expected.Source
	asked := session.Request{OperationID: source.OperationID, Source: source.Source, SourceBoundary: source.SourceBoundary}
	o := current.Operation
	if !found || current.Binding != binding || current.Epoch != expected.SourceEpoch || current.Phase != session.Validated ||
		o == nil || o.Request != asked || o.SourceEpoch != expected.SourceEpoch || o.CheckpointID == nil ||
		*o.CheckpointID != checkpoint.CheckpointID || o.SummaryDispatch != session.ResultReceived {
		return refused(sessionChanged)
	}
	stored, found, err := s.original(binding, checkpoint.OperationID)
	if err != nil {
		return err
	}
	if !found || SourceDigest(stored) != expected.SourceSHA256 ||
		string(session.Encode(originalValue(stored))) != string(session.Encode(originalValue(source))) {
		return refused(sourceChanged)
	}
	admission := session.Admission{Binding: binding, SourceEpoch: expected.SourceEpoch, Request: asked}
	boundary, epoch := s.admissionFiles(admission)
	for _, path := range []string{epoch, boundary} {
		original, found, err := s.admission(path)
		if err != nil {
			return err
		}
		if !found || original.Conflict(admission) != "" {
			return refused(admissionChanged)
		}
	}
	return nil
}

// Observe says what the store can prove about the publication of one operation.
// It never completes one.
func (s *Store) Observe(ctx context.Context, binding session.Binding, operationID string) (Observation, error) {
	if err := begin(ctx); err != nil {
		return Observation{}, err
	}
	if !session.Named(operationID) {
		return Observation{}, refused(publicationID)
	}
	if _, ok := session.ReadBinding(binding.Value()); !ok {
		return Observation{}, refused(Code("CONTEXT_PUBLICATION_BINDING_INVALID"))
	}
	return s.observe(binding, operationID)
}

func (s *Store) observe(binding session.Binding, operationID string) (Observation, error) {
	var none Observation
	path := s.layout.Publication(binding, operationID)
	original, found, err := s.intent(path, binding)
	if err != nil {
		return none, err
	}
	if !found {
		recorded, err := s.operations(binding, false)
		switch {
		case err != nil:
			return none, err
		case recorded[operationID]:
			return Observation{Standing: Unproven}, nil
		}
		return Observation{Standing: Absent}, nil
	}
	if original.request.Checkpoint.OperationID != operationID {
		return none, refused(operationMismatch)
	}
	checkpoint, found, err := s.checkpoint(binding, original.request.Checkpoint.CheckpointID)
	if err != nil {
		return none, err
	}
	observed := Observation{Unproven, &original.request, original.sha}
	if found {
		if !same(checkpoint, original.request.Checkpoint) {
			return none, refused(publicationConflict)
		}
		// Either may have been named by a write that was not proven.
		file := Keyed(s.layout.Checkpoints(binding), checkpoint.CheckpointID)
		for _, proven := range []string{path, file} {
			if err := s.resynced(proven); err != nil {
				return none, err
			}
		}
		observed.Standing = Published
	}
	return observed, nil
}
