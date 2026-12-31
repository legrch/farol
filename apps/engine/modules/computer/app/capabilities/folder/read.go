package folder

import "context"

// Read makes one read of a saved root within the bound of its command. No read
// of a root is begun while an earlier one of it hangs, nor once the bound is
// spent. A read that did not end within the bound may still write what it finds:
// its caller takes nothing from it where Read answers an error.
func (s *Capability) Read(ctx, bound context.Context, root string, read func(context.Context) error) error {
	_, err := within(ctx, bound, s, root, func(ctx context.Context) (struct{}, error) { return struct{}{}, read(ctx) })
	return err
}
