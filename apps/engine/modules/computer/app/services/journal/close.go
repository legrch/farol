package journal

import "context"

// Close stores what is left.
func (j *Journal) Close(ctx context.Context) {
	j.mu.Lock()
	j.closed = true
	j.mu.Unlock()
	j.settled(ctx, true)
}
