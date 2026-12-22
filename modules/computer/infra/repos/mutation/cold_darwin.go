//go:build darwin

package mutation

import "golang.org/x/sys/unix"

func readBootSession() (string, error) { return unix.Sysctl("kern.bootsessionuuid") }
