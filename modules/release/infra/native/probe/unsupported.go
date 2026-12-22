//go:build !darwin

package probe

func supported() bool { return false }
