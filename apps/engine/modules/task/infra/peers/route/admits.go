package route

import "context"

func (s Client) Admits(ctx context.Context) (string, error) {
	return s.Contract.Admits(ctx)
}
