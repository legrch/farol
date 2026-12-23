// Package session holds the records of the private context store as
// TypeScript writes them: their schemas, digests, directory layout, bounded
// read and atomic write. It does not combine records; nothing here decides
// whether a write may happen.
package session

import (
	"github.com/legrch/farol/modules/chat/domain/session"
	"github.com/legrch/farol/pkg/kernel/domain/digest"
)

// Code is why a record was not read or not accepted.
type Code string

func (c Code) Error() string { return string(c) }

// The stored kinds, and the prefix of the codes of each.
const (
	sessionKind     = "context_session"
	checkpointKind  = "context_checkpoint"
	sourceKind      = "context_source"
	summaryKind     = "context_summary"
	attemptKind     = "context_summary_attempt"
	retirementKind  = "context_retirement"
	admissionKind   = "context_admission"
	leaseKind       = "context_admission_lease"
	completionKind  = "context_completion"
	publicationKind = "context_checkpoint_publication"

	sessionCode     = "CONTEXT_STATE"
	checkpointCode  = "CHECKPOINT_STATE"
	sourceCode      = "CONTEXT_SOURCE"
	summaryCode     = "CONTEXT_SUMMARY"
	attemptCode     = "CONTEXT_SUMMARY_ATTEMPT"
	retirementCode  = "CONTEXT_RETIREMENT"
	admissionCode   = "CONTEXT_ADMISSION"
	leaseCode       = "CONTEXT_LEASE"
	completionCode  = "CONTEXT_COMPLETION"
	publicationCode = "CONTEXT_PUBLICATION"

	stateIdentityMismatch = Code("CONTEXT_STATE_IDENTITY_MISMATCH")
	checkpointMismatch    = Code("CHECKPOINT_BINDING_MISMATCH")
	sourceMismatch        = Code("CONTEXT_SOURCE_BINDING_MISMATCH")
	summaryMismatch       = Code("CONTEXT_SUMMARY_BINDING_MISMATCH")
	attemptMismatch       = Code("CONTEXT_SUMMARY_ATTEMPT_BINDING_MISMATCH")
	retirementMismatch    = Code("CONTEXT_RETIREMENT_BINDING_MISMATCH")
	completionMismatch    = Code("CONTEXT_COMPLETION_BINDING_MISMATCH")
	publicationBinding    = Code("CONTEXT_PUBLICATION_BINDING_MISMATCH")
	publicationSource     = Code("CONTEXT_PUBLICATION_SOURCE_MISMATCH")
	publicationDigest     = Code("CONTEXT_PUBLICATION_DIGEST_MISMATCH")
	publicationInvalid    = Code("CONTEXT_PUBLICATION_INVALID")
)

// The bounds of record fields, in code points.
const (
	identityLimit = 160
	cursorLimit   = 512
	urlLimit      = 2048
	turnLimit     = 256
	historyLimit  = 4096
	tokenLength   = 32
)

// Summary is validated content waiting for its checkpoint.
type Summary struct {
	OperationID         string
	Binding             session.Binding
	ProviderOperationID string
	SourceCursor        string
	Content             session.Content
}

// Progress is how far a summary request has come.
type Progress string

const (
	Prepared     Progress = "prepared"
	PossibleSend Progress = "possible_send"
	Unresolved   Progress = "outcome_unknown"
)

// Attempt is the durable trace of one summary request.
type Attempt struct {
	OperationID     string
	Binding         session.Binding
	Source          session.Source
	SourceBoundary  string
	Phase           Progress
	ConversationURL *string
	TurnUserID      *string
	TurnAssistantID *string
}

// Retirement proves which conversation an operation committed to detach.
type Retirement struct {
	OperationID  string
	Binding      session.Binding
	Epoch        int64
	SourceCursor string
}

// Completion proves that an admitted operation reached the next epoch.
type Completion struct {
	Admission        session.Admission
	CheckpointID     string
	CheckpointSHA256 string
}

// Lease names the process that holds the admission of one session.
type Lease struct {
	ProcessID         int64
	ProcessInstanceID string
	Token             string
}

// Expected is what a publication was admitted under.
type Expected struct {
	Source       session.Original
	SourceSHA256 string
	SourceEpoch  int64
	Policy       Policy
}

// Publication is the whole intent to publish one checkpoint.
type Publication struct {
	Checkpoint session.Envelope
	Expected   Expected
}

// TaskBinding is a task directory by the binding its session names, or its key
// alone when that session cannot say.
type TaskBinding struct {
	Readable bool
	Binding  session.Binding
	Key      string
}

func nullable(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

// line is one record as stored. It makes none that reads back differently or
// is refused: the whole record, its wrappers counted in its nesting, is the
// ordered representation the reader yields.
func line(prefix, kind string, rest ...session.Member) ([]byte, error) {
	record := append(session.Object{{Name: "schemaVersion", Value: 1.0}, {Name: "kind", Value: kind}}, rest...)
	if !session.Representable(record) {
		return nil, Code(prefix + "_INVALID")
	}
	return append(session.Encode(record), '\n'), nil
}

func body(prefix, kind, name string, value any) ([]byte, error) {
	return line(prefix, kind, session.Member{Name: name, Value: value})
}

// fault tells a later schema from damage.
func fault(value any, prefix string) error {
	object, _ := value.(session.Object)
	for _, member := range object {
		if member.Name == "schemaVersion" && member.Value != 1.0 {
			return Code(prefix + "_UNSUPPORTED")
		}
	}
	return Code(prefix + "_CORRUPT")
}

// wrapped returns the named members of a record of the given kind.
func wrapped(value any, kind string, names ...string) (map[string]any, bool) {
	fields, ok := session.Fields(value, append([]string{"schemaVersion", "kind"}, names...)...)
	return fields, ok && fields["schemaVersion"] == 1.0 && fields["kind"] == kind
}

// ---- session -----------------------------------------------------------------

// EncodeSession refuses a session its record schema would not read back.
func EncodeSession(s session.Session) ([]byte, error) {
	read, ok := session.Read(s.Value())
	if !ok {
		return nil, Code(sessionCode + "_INVALID")
	}
	return body(sessionCode, sessionKind, "session", read.Value())
}

// DecodeSession accepts the session of the same context, whatever provider
// selection it names now.
func DecodeSession(value any, binding session.Binding) (session.Session, error) {
	s, ok := stored(value)
	if !ok {
		return session.Session{}, fault(value, sessionCode)
	}
	if !s.Binding.SameSession(binding) {
		return session.Session{}, stateIdentityMismatch
	}
	return s, nil
}

func stored(value any) (session.Session, bool) {
	f, ok := wrapped(value, sessionKind, "session")
	if !ok {
		return session.Session{}, false
	}
	return session.Read(f["session"])
}

// DecodeTaskBinding lists the task directory named key by its session record.
func DecodeTaskBinding(value any, key string) TaskBinding {
	s, ok := stored(value)
	if !ok || BindingKey(s.Binding) != key {
		return TaskBinding{Key: key}
	}
	return TaskBinding{Readable: true, Binding: s.Binding}
}

// ---- checkpoint --------------------------------------------------------------

func EncodeCheckpoint(envelope session.Envelope, maximumContent int) ([]byte, error) {
	valid, err := session.ValidateEnvelope(envelope.Value(), maximumContent)
	if err != nil {
		return nil, err
	}
	return body(checkpointCode, checkpointKind, "checkpoint", valid.Value())
}

func DecodeCheckpoint(value any, binding session.Binding, maximumContent int) (session.Envelope, error) {
	f, ok := wrapped(value, checkpointKind, "checkpoint")
	if !ok {
		return session.Envelope{}, fault(value, checkpointCode)
	}
	envelope, err := session.ValidateEnvelope(f["checkpoint"], maximumContent)
	if err != nil {
		return session.Envelope{}, err
	}
	if envelope.Binding != binding {
		return session.Envelope{}, checkpointMismatch
	}
	return envelope, nil
}

// ---- original history --------------------------------------------------------

func originalValue(o session.Original) session.Object {
	return session.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "operationId", Value: o.OperationID},
		{Name: "binding", Value: o.Binding.Value()}, {Name: "source", Value: string(o.Source)},
		{Name: "sourceBoundary", Value: o.SourceBoundary}, {Name: "variant", Value: string(o.Variant)},
		{Name: "history", Value: o.History},
	}
}

func readOriginal(value any) (session.Original, bool) {
	f, ok := session.Fields(value, "schemaVersion", "operationId", "binding", "source", "sourceBoundary", "variant", "history")
	if !ok || f["schemaVersion"] != 1.0 {
		return session.Original{}, false
	}
	var o session.Original
	var valid [6]bool
	o.OperationID, valid[0] = session.Text(f["operationId"], identityLimit)
	o.Binding, valid[1] = session.ReadBinding(f["binding"])
	source, _ := f["source"].(string)
	o.Source = session.Source(source)
	valid[2] = o.Source.Valid()
	o.SourceBoundary, valid[3] = session.Text(f["sourceBoundary"], identityLimit)
	variant, _ := f["variant"].(string)
	o.Variant = session.Variant(variant)
	valid[4] = o.Variant == session.ReplacementHistory || o.Variant == session.CompactionItem
	o.History, valid[5] = f["history"].([]any)
	// Before any digest or comparison is taken over it.
	if valid[5] = valid[5] && session.Representable(o.History); valid[5] {
		o.History = session.Copy(o.History).([]any)
	}
	return o, valid == [6]bool{true, true, true, true, true, true} && len(o.History) <= historyLimit
}

func EncodeOriginal(original session.Original) ([]byte, error) {
	read, ok := readOriginal(originalValue(original))
	if !ok {
		return nil, Code(sourceCode + "_INVALID")
	}
	return body(sourceCode, sourceKind, "source", originalValue(read))
}

func DecodeOriginal(value any, binding session.Binding) (session.Original, error) {
	f, ok := wrapped(value, sourceKind, "source")
	var o session.Original
	if ok {
		o, ok = readOriginal(f["source"])
	}
	if !ok {
		return session.Original{}, fault(value, sourceCode)
	}
	if o.Binding != binding {
		return session.Original{}, sourceMismatch
	}
	return o, nil
}

// ---- summary -----------------------------------------------------------------

func (s Summary) value() session.Object {
	return session.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "operationId", Value: s.OperationID},
		{Name: "binding", Value: s.Binding.Value()}, {Name: "providerOperationId", Value: s.ProviderOperationID},
		{Name: "sourceCursor", Value: s.SourceCursor}, {Name: "content", Value: s.Content.Value()},
	}
}

// readSummary reads everything but the content, which the caller validates
// against its budget.
func readSummary(value any) (Summary, any, bool) {
	f, ok := session.Fields(value, "schemaVersion", "operationId", "binding", "providerOperationId", "sourceCursor", "content")
	if !ok || f["schemaVersion"] != 1.0 {
		return Summary{}, nil, false
	}
	var s Summary
	var valid [4]bool
	s.OperationID, valid[0] = session.Text(f["operationId"], identityLimit)
	s.Binding, valid[1] = session.ReadBinding(f["binding"])
	s.ProviderOperationID, valid[2] = session.Text(f["providerOperationId"], identityLimit)
	s.SourceCursor, valid[3] = session.Text(f["sourceCursor"], cursorLimit)
	return s, f["content"], valid == [4]bool{true, true, true, true}
}

func EncodeSummary(summary Summary, maximumContent int) ([]byte, error) {
	read, content, ok := readSummary(summary.value())
	if !ok {
		return nil, Code(summaryCode + "_INVALID")
	}
	valid, err := session.ValidateContent(content, maximumContent)
	if err != nil {
		return nil, err
	}
	read.Content = valid
	return body(summaryCode, summaryKind, "summary", read.value())
}

func DecodeSummary(value any, binding session.Binding, maximumContent int) (Summary, error) {
	f, ok := wrapped(value, summaryKind, "summary")
	var s Summary
	var content any
	if ok {
		s, content, ok = readSummary(f["summary"])
	}
	if !ok {
		return Summary{}, fault(value, summaryCode)
	}
	if s.Binding != binding {
		return Summary{}, summaryMismatch
	}
	valid, err := session.ValidateContent(content, maximumContent)
	if err != nil {
		return Summary{}, err
	}
	s.Content = valid
	return s, nil
}

// ---- summary attempt ---------------------------------------------------------

func (a Attempt) value() session.Object {
	return session.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "operationId", Value: a.OperationID},
		{Name: "binding", Value: a.Binding.Value()}, {Name: "source", Value: string(a.Source)},
		{Name: "sourceBoundary", Value: a.SourceBoundary}, {Name: "phase", Value: string(a.Phase)},
		{Name: "conversationUrl", Value: nullable(a.ConversationURL)},
		{Name: "turnUserId", Value: nullable(a.TurnUserID)},
		{Name: "turnAssistantId", Value: nullable(a.TurnAssistantID)},
	}
}

func readAttempt(value any) (Attempt, bool) {
	f, ok := session.Fields(value, "schemaVersion", "operationId", "binding", "source", "sourceBoundary", "phase", "conversationUrl", "turnUserId", "turnAssistantId")
	if !ok || f["schemaVersion"] != 1.0 {
		return Attempt{}, false
	}
	var a Attempt
	var valid [8]bool
	a.OperationID, valid[0] = session.Text(f["operationId"], identityLimit)
	a.Binding, valid[1] = session.ReadBinding(f["binding"])
	source, _ := f["source"].(string)
	a.Source = session.Source(source)
	valid[2] = a.Source.Valid()
	a.SourceBoundary, valid[3] = session.Text(f["sourceBoundary"], identityLimit)
	phase, _ := f["phase"].(string)
	a.Phase = Progress(phase)
	valid[4] = a.Phase == Prepared || a.Phase == PossibleSend || a.Phase == Unresolved
	a.ConversationURL, valid[5] = session.Nullable(f["conversationUrl"], urlLimit)
	a.TurnUserID, valid[6] = session.Nullable(f["turnUserId"], turnLimit)
	a.TurnAssistantID, valid[7] = session.Nullable(f["turnAssistantId"], turnLimit)
	return a, valid == [8]bool{true, true, true, true, true, true, true, true}
}

// EncodeAttempt also refuses an assistant turn without its user turn, which is
// not a recordable attempt.
func EncodeAttempt(attempt Attempt) ([]byte, error) {
	read, ok := readAttempt(attempt.value())
	if !ok || (read.TurnAssistantID != nil && read.TurnUserID == nil) {
		return nil, Code(attemptCode + "_INVALID")
	}
	return body(attemptCode, attemptKind, "attempt", read.value())
}

func DecodeAttempt(value any, binding session.Binding) (Attempt, error) {
	f, ok := wrapped(value, attemptKind, "attempt")
	var a Attempt
	if ok {
		a, ok = readAttempt(f["attempt"])
	}
	if !ok {
		return Attempt{}, fault(value, attemptCode)
	}
	if a.Binding != binding {
		return Attempt{}, attemptMismatch
	}
	return a, nil
}

// ---- retirement --------------------------------------------------------------

func (r Retirement) value() session.Object {
	return session.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "operationId", Value: r.OperationID},
		{Name: "binding", Value: r.Binding.Value()}, {Name: "epoch", Value: float64(r.Epoch)},
		{Name: "sourceCursor", Value: r.SourceCursor},
	}
}

func readRetirement(value any) (Retirement, bool) {
	f, ok := session.Fields(value, "schemaVersion", "operationId", "binding", "epoch", "sourceCursor")
	if !ok || f["schemaVersion"] != 1.0 {
		return Retirement{}, false
	}
	var r Retirement
	var valid [4]bool
	r.OperationID, valid[0] = session.Text(f["operationId"], identityLimit)
	r.Binding, valid[1] = session.ReadBinding(f["binding"])
	r.Epoch, valid[2] = session.Positive(f["epoch"])
	r.SourceCursor, valid[3] = session.Text(f["sourceCursor"], cursorLimit)
	return r, valid == [4]bool{true, true, true, true}
}

func EncodeRetirement(retirement Retirement) ([]byte, error) {
	read, ok := readRetirement(retirement.value())
	if !ok {
		return nil, Code(retirementCode + "_INVALID")
	}
	return body(retirementCode, retirementKind, "retirement", read.value())
}

func DecodeRetirement(value any, binding session.Binding) (Retirement, error) {
	f, ok := wrapped(value, retirementKind, "retirement")
	var r Retirement
	if ok {
		r, ok = readRetirement(f["retirement"])
	}
	if !ok {
		return Retirement{}, fault(value, retirementCode)
	}
	if r.Binding != binding {
		return Retirement{}, retirementMismatch
	}
	return r, nil
}

// ---- admission, lease and completion -----------------------------------------

func admissionValue(a session.Admission) session.Object {
	return session.Object{
		{Name: "binding", Value: a.Binding.Value()}, {Name: "sourceEpoch", Value: float64(a.SourceEpoch)},
		{Name: "request", Value: a.Request.Value()},
	}
}

func readAdmission(value any) (session.Admission, bool) {
	f, ok := session.Fields(value, "binding", "sourceEpoch", "request")
	if !ok {
		return session.Admission{}, false
	}
	var a session.Admission
	var valid [3]bool
	a.Binding, valid[0] = session.ReadBinding(f["binding"])
	a.SourceEpoch, valid[1] = session.Positive(f["sourceEpoch"])
	a.Request, valid[2] = session.ReadRequest(f["request"])
	return a, valid == [3]bool{true, true, true}
}

// EncodeAdmission checks nothing: TypeScript writes the admission it was asked
// for, and the session's own rules refuse an invalid request before it.
func EncodeAdmission(admission session.Admission) ([]byte, error) {
	return body(admissionCode, admissionKind, "admission", admissionValue(admission))
}

func DecodeAdmission(value any) (session.Admission, error) {
	f, ok := wrapped(value, admissionKind, "admission")
	var a session.Admission
	if ok {
		a, ok = readAdmission(f["admission"])
	}
	if !ok {
		return session.Admission{}, fault(value, admissionCode)
	}
	return a, nil
}

func EncodeLease(lease Lease) ([]byte, error) {
	return line(leaseCode, leaseKind,
		session.Member{Name: "processId", Value: float64(lease.ProcessID)},
		session.Member{Name: "processInstanceId", Value: lease.ProcessInstanceID},
		session.Member{Name: "token", Value: lease.Token})
}

// hexadecimal reports whether s is length lowercase hexadecimal bytes.
func hexadecimal(s string, length int) bool {
	if len(s) != length {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func DecodeLease(value any) (Lease, error) {
	f, ok := wrapped(value, leaseKind, "processId", "processInstanceId", "token")
	var lease Lease
	var valid [2]bool
	if ok {
		lease.ProcessID, valid[0] = session.Positive(f["processId"])
		lease.ProcessInstanceID, _ = f["processInstanceId"].(string)
		lease.Token, valid[1] = session.Text(f["token"], tokenLength)
		_, short := session.Text(f["token"], tokenLength-1)
		ok = valid == [2]bool{true, true} && !short && hexadecimal(lease.ProcessInstanceID, tokenLength)
	}
	if !ok {
		return Lease{}, fault(value, leaseCode)
	}
	return lease, nil
}

func EncodeCompletion(completion Completion) ([]byte, error) {
	return line(completionCode, completionKind,
		session.Member{Name: "admission", Value: admissionValue(completion.Admission)},
		session.Member{Name: "checkpointId", Value: completion.CheckpointID},
		session.Member{Name: "checkpointSHA256", Value: completion.CheckpointSHA256})
}

// DecodeCompletion does not compare the admission with the admission records;
// the store that reads them does.
func DecodeCompletion(value any, binding session.Binding, operationID string) (Completion, error) {
	f, ok := wrapped(value, completionKind, "admission", "checkpointId", "checkpointSHA256")
	var c Completion
	var valid [2]bool
	if ok {
		c.Admission, valid[0] = readAdmission(f["admission"])
		c.CheckpointID, valid[1] = session.Text(f["checkpointId"], identityLimit)
		c.CheckpointSHA256, _ = f["checkpointSHA256"].(string)
		ok = valid == [2]bool{true, true} && digest.Valid(c.CheckpointSHA256)
	}
	if !ok {
		return Completion{}, fault(value, completionCode)
	}
	if c.Admission.Binding != binding || c.Admission.Request.OperationID != operationID {
		return Completion{}, completionMismatch
	}
	return c, nil
}

// completedOperation is the operation a completion record names, before the
// binding it must belong to is judged.
func completedOperation(value any) (string, error) {
	f, ok := wrapped(value, completionKind, "admission", "checkpointId", "checkpointSHA256")
	if ok {
		var admission session.Admission
		if admission, ok = readAdmission(f["admission"]); ok {
			return admission.Request.OperationID, nil
		}
	}
	return "", completionCorrupt
}

// ---- publication -------------------------------------------------------------

// Value is the request in the key order its digest is taken over.
func (p Publication) Value() session.Object {
	return session.Object{
		{Name: "checkpoint", Value: p.Checkpoint.Value()},
		{Name: "expected", Value: session.Object{
			{Name: "source", Value: originalValue(p.Expected.Source)},
			{Name: "sourceSHA256", Value: p.Expected.SourceSHA256},
			{Name: "sourceEpoch", Value: float64(p.Expected.SourceEpoch)},
			{Name: "policy", Value: p.Expected.Policy.value()},
		}},
	}
}

// publication is a request that satisfies its schema and whose checkpoint is
// not validated yet.
type publication struct {
	checkpoint any
	expected   Expected
}

func readPublication(value any) (publication, bool) {
	f, ok := session.Fields(value, "checkpoint", "expected")
	if !ok {
		return publication{}, false
	}
	e, ok := session.Fields(f["expected"], "source", "sourceSHA256", "sourceEpoch", "policy")
	if !ok {
		return publication{}, false
	}
	p := publication{checkpoint: f["checkpoint"]}
	var valid [3]bool
	p.expected.Source, valid[0] = readOriginal(e["source"])
	p.expected.SourceSHA256, _ = e["sourceSHA256"].(string)
	p.expected.SourceEpoch, valid[1] = session.Positive(e["sourceEpoch"])
	p.expected.Policy, valid[2] = readPolicy(e["policy"])
	return p, valid == [3]bool{true, true, true} && digest.Valid(p.expected.SourceSHA256)
}

// check validates the checkpoint and that it was made from the expected
// source.
func (p publication) check(maximumContent int) (Publication, error) {
	envelope, err := session.ValidateEnvelope(p.checkpoint, maximumContent)
	if err != nil {
		return Publication{}, err
	}
	source := p.expected.Source
	if envelope.Binding != source.Binding || envelope.OperationID != source.OperationID ||
		envelope.Source != source.Source || envelope.SourceBoundary != source.SourceBoundary ||
		envelope.Epoch != p.expected.SourceEpoch || Digest(originalValue(source)) != p.expected.SourceSHA256 {
		return Publication{}, publicationSource
	}
	return Publication{envelope, p.expected}, nil
}

// CheckPublication accepts a request a caller built.
func CheckPublication(value any, maximumContent int) (Publication, error) {
	p, ok := readPublication(value)
	if !ok {
		return Publication{}, publicationInvalid
	}
	return p.check(maximumContent)
}

// EncodePublication returns the record and the digest of its request.
func EncodePublication(request Publication, maximumContent int) ([]byte, string, error) {
	checked, err := CheckPublication(request.Value(), maximumContent)
	if err != nil {
		return nil, "", err
	}
	value := checked.Value()
	sum := Digest(value)
	data, err := line(publicationCode, publicationKind,
		session.Member{Name: "request", Value: value},
		session.Member{Name: "requestSHA256", Value: sum})
	if err != nil {
		return nil, "", err
	}
	return data, sum, nil
}

func DecodePublication(value any, binding session.Binding, maximumContent int) (Publication, string, error) {
	f, ok := wrapped(value, publicationKind, "request", "requestSHA256")
	var p publication
	var sum string
	if ok {
		p, ok = readPublication(f["request"])
		sum, _ = f["requestSHA256"].(string)
		ok = ok && digest.Valid(sum)
	}
	if !ok {
		return Publication{}, "", fault(value, publicationCode)
	}
	request, err := p.check(maximumContent)
	if err != nil {
		return Publication{}, "", err
	}
	if request.Checkpoint.Binding != binding {
		return Publication{}, "", publicationBinding
	}
	if Digest(request.Value()) != sum {
		return Publication{}, "", publicationDigest
	}
	return request, sum, nil
}

// SourceDigest is what a publication expects of the original history it was
// made from.
func SourceDigest(original session.Original) string { return Digest(originalValue(original)) }
