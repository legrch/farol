package mutation

import (
	"context"

	app "github.com/legrch/farol/modules/computer/app/services/mutation"
)

type ReadRequest = CheckRequest
type ReadResponse = ExecuteResponse

func (c *Contract) Read(ctx context.Context, r ReadRequest) (*ReadResponse, error) {
	if c == nil || c.service == nil {
		return nil, boundary(nil)
	}
	out, err := c.service.Read(ctx, app.ReadQuery(toApp(r)))
	if err != nil || out == nil {
		return nil, boundary(err)
	}
	return response((*app.ExecuteResult)(out)), nil
}
