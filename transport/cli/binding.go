package cli

import (
	"strconv"

	"github.com/legrch/farol/pkg/profile"
)

// Binding parses the selected-profile flags every inherited-host inspection
// and recovery command takes: exactly --profile, --profile-root,
// --profile-device, --profile-inode and --expected-build, each once, in any
// order, each with a non-empty value. Device and inode are canonical decimals,
// the expected build must equal buildID, and the result must be a valid
// profile binding. It performs no IO; ok is false on any other input.
func Binding(args []string, buildID string) (profile.Binding, bool) {
	values := make(map[string]string)
	if len(args) != 10 {
		return profile.Binding{}, false
	}
	for i := 0; i < len(args); i += 2 {
		name := args[i]
		if values[name] != "" || args[i+1] == "" {
			return profile.Binding{}, false
		}
		switch name {
		case "--profile", "--profile-root", "--profile-device", "--profile-inode", "--expected-build":
			values[name] = args[i+1]
		default:
			return profile.Binding{}, false
		}
	}
	device, de := strconv.ParseUint(values["--profile-device"], 10, 64)
	inode, ie := strconv.ParseUint(values["--profile-inode"], 10, 64)
	b := profile.Binding{ProfileID: values["--profile"], Root: values["--profile-root"], Device: device, Inode: inode}
	return b, de == nil && ie == nil && strconv.FormatUint(device, 10) == values["--profile-device"] && strconv.FormatUint(inode, 10) == values["--profile-inode"] && values["--expected-build"] == buildID && profile.ValidBinding(b)
}
