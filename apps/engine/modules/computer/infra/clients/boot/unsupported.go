//go:build !darwin && !linux

package boot

func readKernelBootUUID() (string, error) {
	return "", ErrUnavailable
}
