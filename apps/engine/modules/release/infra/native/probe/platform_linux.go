//go:build linux && farol_linux_desk

package probe

// /bin/ps answers the same question here.
func supported() bool { return true }
