package custody

import "context"

// enter takes the lock unless ctx ends first, and says whether it did.
func (g gate) enter(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case g <- struct{}{}:
	}
	if ctx.Err() != nil {
		g.unlock()
		return false
	}
	return true
}
