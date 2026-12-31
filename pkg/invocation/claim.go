package invocation

import (
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
)

// Claims is a claim set of one backend lifetime, for Once: an operation ID is
// admitted once and never forgotten. Each set is its own and safe to share.
func Claims() func(string) error {
	var mu sync.Mutex
	claimed := fence.New()
	return func(operation string) error {
		mu.Lock()
		defer mu.Unlock()
		return claimed.Claim(operation)
	}
}
