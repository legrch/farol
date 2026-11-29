package mutation

import (
	"context"

	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
)

type ReadRequest = CheckRequest
type ReadResponse = ExecuteResponse

func (c *Contract) Read(ctx context.Context, r ReadRequest) (*ReadResponse, error) {
	if c == nil || c.service == nil {
		return nil, boundary(nil)
	}
	out, err := c.service.Read(ctx, toApp(r))
	if err != nil || out == nil {
		return nil, boundary(err)
	}
	return response(out), nil
}

// Retain returns r without its payload (file content or edits) together with
// the request digest Read compares with the journal. The returned request keeps
// the correlation fields and each operation's path and expected hash, which is
// all ReadRetained and a receipt cross-check need. A caller that executed r once
// can hold this instead of the payload.
func (c *Contract) Retain(r ExecuteRequest) (ExecuteRequest, string, error) {
	if c == nil || c.service == nil {
		return r, "", boundary(nil)
	}
	computed, err := c.service.Digest(context.Background(), mutationsvc.DigestQuery{Request: toApp(r)})
	if err != nil {
		return r, "", boundary(err)
	}
	digest := computed.Digest
	switch v := r.Operation.(type) {
	case Write:
		r.Operation = Write{RelativePath: v.RelativePath, ExpectedSHA256: cloneHash(v.ExpectedSHA256)}
	case Edit:
		r.Operation = Edit{RelativePath: v.RelativePath, ExpectedSHA256: v.ExpectedSHA256}
	}
	return r, digest, nil
}

// ReadRetained is Read for a request returned by Retain. An empty digest means
// the request still carries its payload and is read exactly like Read. Authority,
// workspace and disclosure checks are identical in both cases.
func (c *Contract) ReadRetained(ctx context.Context, r ReadRequest, digest string) (*ReadResponse, error) {
	if digest == "" {
		return c.Read(ctx, r)
	}
	if c == nil || c.service == nil {
		return nil, boundary(nil)
	}
	out, err := c.service.ReadDigest(ctx, mutationsvc.ReadDigestQuery{Request: toApp(r), Digest: digest})
	if err != nil || out == nil || out.Response == nil {
		return nil, boundary(err)
	}
	return response(out.Response), nil
}
