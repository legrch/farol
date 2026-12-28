package install

// SlotBindingDecision classifies only this immutable publication. Confirmation
// grants no update admission, helper readiness or installation acceptance.
type SlotBindingDecision uint8

const (
	SlotBindingConfirmed SlotBindingDecision = iota + 1
	SlotBindingRefused
	SlotBindingUnknown
)

type SlotBindingResult struct {
	Decision SlotBindingDecision
	Code     string
}
