package verification

import (
	"os"
	"regexp"
	"strconv"
)

var bootForm = regexp.MustCompile(`(?m)^btime ([1-9][0-9]*)$`)

// booted is what the kernel says of its own start, in milliseconds.
func booted() (int64, bool) {
	data, err := os.ReadFile("/proc/stat")
	match := bootForm.FindSubmatch(data)
	if err != nil || match == nil {
		return 0, false
	}
	seconds, err := strconv.ParseInt(string(match[1]), 10, 64)
	return seconds * 1000, err == nil
}
