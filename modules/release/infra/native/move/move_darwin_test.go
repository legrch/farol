//go:build darwin

package move

func disposableMove(l int, ln string, r int, rn string, exchange bool) error {
	return darwinMove(l, ln, r, rn, exchange)
}
