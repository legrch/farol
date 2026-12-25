//go:build linux

package process

import (
	"os"
	"strconv"
	"strings"
)

// livingMembers counts the processes of a group that are no zombies, whoever
// they belong to.
func livingMembers(group int) (int, error) {
	directory, err := os.Open("/proc")
	if err != nil {
		return 0, err
	}
	defer directory.Close()
	names, err := directory.Readdirnames(-1)
	if err != nil {
		return 0, err
	}
	living := 0
	for _, name := range names {
		if _, err := strconv.Atoi(name); err != nil {
			continue
		}
		raw, err := os.ReadFile("/proc/" + name + "/stat")
		if err != nil {
			continue // It has ended.
		}
		// The name in brackets may hold anything; state, parent and group follow it.
		text := string(raw)
		fields := strings.Fields(text[strings.LastIndexByte(text, ')')+1:])
		if len(fields) > 2 && fields[2] == strconv.Itoa(group) && fields[0] != "Z" && fields[0] != "X" {
			living++
		}
	}
	return living, nil
}
