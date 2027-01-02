package fence

import (
	"errors"
	"slices"
	"testing"
)

// evaluate runs a filter as the kernel does, over one call's data.
func evaluate(t *testing.T, filter []instruction, architecture, call uint32, arguments ...uint64) uint32 {
	t.Helper()
	word := func(offset uint32) uint32 {
		switch {
		case offset == dataCall:
			return call
		case offset == dataArchitecture:
			return architecture
		case offset >= dataArguments && offset%4 == 0:
			index := int(offset-dataArguments) / 8
			if index >= len(arguments) {
				return 0
			}
			return uint32(arguments[index] >> (8 * ((offset - dataArguments) % 8)))
		}
		t.Fatal("load outside the call's data", offset)
		return 0
	}
	var a uint32
	for at := 0; ; at++ {
		if at >= len(filter) {
			t.Fatal("the filter ended without an answer")
		}
		i := filter[at]
		taken := false
		switch i.Code {
		case bpfLoad:
			a = word(i.K)
			continue
		case bpfAnd:
			a &= i.K
			continue
		case bpfReturn:
			return i.K
		case bpfEqual:
			taken = a == i.K
		case bpfAtMost:
			taken = a > i.K
		default:
			t.Fatal("unknown instruction", i)
		}
		if taken {
			at += int(i.Jt)
		} else {
			at += int(i.Jf)
		}
	}
}

const (
	denies  = actionError | errorPermission
	unknown = actionError | errorNoCall
)

func TestFilterAnswersEveryRule(t *testing.T) {
	for _, architecture := range []string{"amd64", "arm64"} {
		m, _ := machineFor(architecture)
		for _, signals := range []bool{false, true} {
			filter, err := program(architecture, signals)
			if err != nil || len(filter) > 4096 {
				t.Fatal(architecture, len(filter), err)
			}
			check := func(want uint32, name string, arguments ...uint64) {
				t.Helper()
				number, ok := m.calls[name]
				if !ok {
					if !callsAbsentARM64[name] || architecture != "arm64" {
						t.Fatal(architecture, "has no", name)
					}
					return
				}
				if got := evaluate(t, filter, m.architecture, number, arguments...); got != want {
					t.Errorf("%s signals=%v %s%v: %#x, want %#x", architecture, signals, name, arguments, got, want)
				}
			}
			for _, family := range []uint64{1, 2, 10, 16, 17, 40} {
				check(denies, "socket", family, 1)
			}
			for _, name := range denied {
				check(denies, name)
			}
			for _, name := range unsupported {
				check(actionError|errorUnsupported, name)
			}
			for _, name := range notified {
				check(actionNotify, name)
			}
			const closeOnExec = 0x80000
			check(actionAllow, "socketpair", 1, 1|closeOnExec)
			check(actionAllow, "socketpair", 1, 5)
			check(denies, "socketpair", 1, 2)
			check(denies, "socketpair", 1, 3)
			check(denies, "socketpair", 2, 1)
			// Strict mode, a plain filter, its thread, log and speculation flags
			// and the questions stay; a listener is refused with any other flag.
			for _, flags := range []uint64{0, 1, 2, 4, 16, 1 | 2 | 4 | 16} {
				check(actionAllow, "seccomp", 1, flags)
				check(denies, "seccomp", 1, flags|newListener)
			}
			check(actionAllow, "seccomp", 0, 0)
			check(actionAllow, "seccomp", 2, 0)
			check(unknown, "clone3")
			check(actionAllow, "clone", 0x1200011)
			for _, namespace := range []uint64{0x00020000, 0x02000000, 0x04000000, 0x08000000, 0x10000000, 0x20000000, 0x40000000} {
				check(denies, "clone", namespace|17)
			}
			for _, rule := range ownOnly {
				arguments := make([]uint64, 3)
				for index, value := range rule.own {
					arguments[index] = uint64(value)
				}
				check(actionAllow, rule.name, arguments...)
				for index := range rule.own {
					other := slices.Clone(arguments)
					other[index] = 4321
					check(denies, rule.name, other...)
				}
			}
			// Only what reads, or changes the descriptor alone, passes. The kernel
			// ignores the high word of a request, and so does the filter.
			for _, request := range []uint64{0x5450, 0x5451, 0x5421, 0x5452, 0x541b, 0x5401, 0x802c542a, 0x5413, 0x540f, 0x5429, 0x5411,
				0x40049409, 0x4020940d, 0x80086601, 0x801c581f, 0xc020660b} {
				check(actionAllow, "ioctl", 3, request)
				check(actionAllow, "ioctl", 3, request|0xffffffff<<32)
			}
			const noTerminal = actionError | 25
			for name, request := range map[string]uint64{
				"FIOSETOWN":        0x8901,
				"SIOCSPGRP":        0x8902,
				"verity":           0x40806685,
				"btrfs snapshot":   0x50009401,
				"btrfs create":     0x5000940e,
				"btrfs destroy":    0x5000940f,
				"btrfs snapshot 2": 0x50009417,
				"btrfs create 2":   0x50009418,
				"btrfs flags":      0x4008941a,
				"btrfs destroy 2":  0x5000943f,
				"set flags":        0x40086602,
				"set flags 32":     0x40046602,
				"set attributes":   0x401c5820,
				"version":          0x40087602,
				"deduplicate":      0xc0189436,
				"trim":             0xc0185879,
				"encryption":       0x800c6613,
				"type":             0x5412,
				"console":          0x541c,
				"terminal":         0x540e,
				"TCSETS":           0x5402,
				"window":           0x5414,
				"foreground":       0x5410,
				"pidfd namespace":  0xff01,
				"none":             0,
			} {
				if request != 0 {
					check(noTerminal, "ioctl", 3, request)
				}
				check(noTerminal, "ioctl", 3, request|1<<40)
				_ = name
			}
			want := uint32(denies)
			if signals {
				want = actionAllow
			}
			for _, name := range signalling {
				check(want, name, 4321, 9)
			}
			// The same for fcntl: no owner, no signal, no lease and no notice of a
			// directory, whatever the kernel confines.
			for _, control := range []uint64{0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 16, 36, 37, 38, 1025, 1027, 1028, 1030, 1031, 1032, 1033, 1034} {
				check(actionAllow, "fcntl", 3, control)
			}
			for _, control := range []uint64{8, 10, 15, 1024, 1026, 1036, 1038, 4096} {
				check(actionError|22, "fcntl", 3, control)
			}
			// Attributes read by name need no right of Landlock; an open file does.
			for _, name := range []string{"getxattr", "lgetxattr", "listxattr", "llistxattr", "getxattrat", "listxattrat"} {
				check(actionError|errorUnsupported, name)
			}
			for _, name := range []string{"kcmp", "process_madvise", "process_mrelease", "quotactl", "quotactl_fd", "statmount", "listmount"} {
				check(denies, name)
			}
			check(actionAllow, "migrate_pages", 0)
			check(denies, "migrate_pages", 4321)
			check(actionAllow, "move_pages", 0)
			check(denies, "move_pages", 4321)
			check(actionAllow, "get_robust_list", 0)
			check(denies, "get_robust_list", 4321)
			check(actionAllow, "prctl", 1)
			check(denies, "prctl", 62)
			// Reads, writes and the end of a process are not this filter's.
			for _, number := range map[string][]uint32{
				"amd64": {0, 1, 60, 257},
				"arm64": {56, 63, 64, 93},
			}[architecture] {
				if got := evaluate(t, filter, m.architecture, number); got != actionAllow {
					t.Error(architecture, "ordinary call", number, got)
				}
			}
			if got := evaluate(t, filter, m.architecture, lastCall+1); got != unknown {
				t.Error(architecture, "a later call", got)
			}
			// The 32-bit entry, another machine and x32 end the process.
			for _, other := range []uint32{0x40000003, 0x40000028, 0, 0xc000003e ^ m.architecture} {
				if got := evaluate(t, filter, other, 1); got != actionKill {
					t.Error(architecture, "foreign architecture", other, got)
				}
			}
			if m.foreign {
				if got := evaluate(t, filter, m.architecture, foreignCalls|1); got != actionKill {
					t.Error("x32 entry", got)
				}
			}
		}
	}
}

func TestFilterNeedsAKnownMachine(t *testing.T) {
	for _, architecture := range []string{"", "386", "arm", "riscv64"} {
		var refused *Refusal
		if _, err := program(architecture, true); !errors.As(err, &refused) || refused.Reason != Confined {
			t.Fatal(architecture, err)
		}
	}
}

// A call without a number would be a rule that silently does nothing.
func TestFilterNamesHaveNumbers(t *testing.T) {
	names := slices.Concat(denied, unsupported, notified, signalling, []string{"clone", "clone3", "socketpair", "ioctl", "fcntl", "seccomp", "prctl"})
	for _, rule := range ownOnly {
		names = append(names, rule.name)
	}
	for _, name := range names {
		if _, ok := callsAMD64[name]; !ok {
			t.Error("amd64", name)
		}
		if _, ok := callsARM64[name]; !ok && !callsAbsentARM64[name] {
			t.Error("arm64", name)
		}
	}
	if len(names) != len(callsAMD64) {
		t.Error("a number without a rule", len(names), len(callsAMD64))
	}
	b := &builder{machine: machine{
		foreign: true,
		calls:   map[string]uint32{},
	}}
	if b.call("chmod", answer(actionNotify)); b.missing != "chmod" {
		t.Error("a missing number was not noticed")
	}
}
