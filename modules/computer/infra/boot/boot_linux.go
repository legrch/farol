package boot

import (
	"os"
	"strings"
)

// The kernel draws this UUID once per boot and serves it read only, so like
// Darwin's kern.bootsessionuuid it is stable until the next boot and differs
// after it, and no run-marker or caller can set it. The file ends in exactly
// one newline; anything else is left for canonical to refuse.
func readKernelBootUUID() (string, error) {
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", ErrUnavailable
	}
	return strings.TrimSuffix(string(raw), "\n"), nil
}
