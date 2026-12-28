package recovery

// Code is a stable recovery refusal.
type Code string

func (c Code) Error() string { return string(c) }

// Refused is the refusal of one preserved-profile recovery: the archive policy,
// the preservation service and the portable native stub all answer with it.
const Refused Code = "CHAT_PRESERVED_RECOVERY_REFUSED"

// EmptyRefused is the refusal of one empty recovery selection.
const EmptyRefused Code = "CHAT_EMPTY_RECOVERY_REFUSED"

// InterruptedRefused is the refusal of one interrupted retirement selection.
const InterruptedRefused Code = "CHAT_INTERRUPTED_RETIREMENT_REFUSED"
