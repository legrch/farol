// Package image answers whether an application image on disk is the one a
// digest names. It holds no expectation of its own: the asker brings the path
// and the digest, and every question reads the tree again.
package image

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
)

// ErrUnverified refuses an image that was not shown to be the expected one.
var ErrUnverified = failure.New(failure.Refused, "RELEASE_IMAGE_UNVERIFIED")

// Service verifies images.
type Service struct{ trees client.TreeMeasure }

// New composes the service; without a measure it refuses everything.
func New(trees client.TreeMeasure) *Service { return &Service{trees: trees} }

// VerifyCommand names the image and what its tree has to be.
type VerifyCommand struct{ Path, TreeSHA256 string }

// VerifyResult is empty: the tree is the expected one.
type VerifyResult struct{}

// Verify reads the tree at Path now.
func (s *Service) Verify(ctx context.Context, command VerifyCommand) (*VerifyResult, error) {
	if s == nil || s.trees == nil || command.Path == "" || !digest.Valid(command.TreeSHA256) {
		return nil, ErrUnverified
	}
	if err := s.trees.Measure(ctx, command.Path, command.TreeSHA256); err != nil {
		return nil, ErrUnverified
	}
	return &VerifyResult{}, nil
}
