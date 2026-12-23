package client

import "context"

// TreeMeasure reads one physical application tree and refuses one whose
// farol.tree-digest/v2 is not the expected one. A success says what the tree
// held while it was read: it grants no permission to run it, and it says
// nothing about a later moment.
type TreeMeasure interface {
	Measure(ctx context.Context, path, treeSHA256 string) error
}
