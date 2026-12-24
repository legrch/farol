// Package owner holds what every live Chat owner is serialized by.
package owner

// Gate serializes the entire current callback and all live state changes. Boot
// supplies a dedicated gate per owner. Lock/Unlock perform no native IO. Callers
// cannot reenter the owner or acquire Computer while holding this gate.
type Gate interface {
	Lock()
	Unlock()
}
