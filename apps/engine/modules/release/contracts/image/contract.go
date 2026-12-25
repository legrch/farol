// Package image publishes Release's answer to whether an application image on
// disk is the one a digest names, to a consumer that runs files of it.
package image

import (
	"context"
	"errors"

	app "github.com/legrch/farol/apps/engine/modules/release/app/services/image"
)

// verifier is what this contract asks of the image service.
type verifier interface {
	Verify(context.Context, app.VerifyCommand) (*app.VerifyResult, error)
}

// Contract is the published verification of an image.
type Contract struct{ service verifier }

// New publishes service; a nil one refuses everything.
func New(service verifier) *Contract {
	if service == (*app.Service)(nil) {
		return &Contract{}
	}
	return &Contract{service: service}
}

// VerifyRequest names the image and its farol.tree-digest/v2.
type VerifyRequest struct{ Path, TreeSHA256 string }

// VerifyResponse is empty: the tree was the expected one while it was read.
type VerifyResponse struct{}

// ErrUnverified says that the image was not shown to be the expected one.
var ErrUnverified = errors.New("RELEASE_IMAGE_UNVERIFIED")

// Verify reads the tree again on every call.
func (c *Contract) Verify(ctx context.Context, request VerifyRequest) (*VerifyResponse, error) {
	if c == nil || c.service == nil {
		return nil, ErrUnverified
	}
	if _, err := c.service.Verify(ctx, app.VerifyCommand{Path: request.Path, TreeSHA256: request.TreeSHA256}); err != nil {
		return nil, ErrUnverified
	}
	return &VerifyResponse{}, nil
}
