//go:build !darwin && !(linux && farol_linux_desk)

package probe

func supported() bool { return false }
