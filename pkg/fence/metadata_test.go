package fence

import "testing"

func TestChangeOfReadsEveryNotifiedCall(t *testing.T) {
	const cwd = uint64(0xffffff9c) // AT_FDCWD as the kernel passes it
	const name, times = 0x7000, 0x8000
	for call, test := range map[string]struct {
		arguments [6]uint64
		want      change
	}{
		"chmod": {[6]uint64{name, 0o755}, change{
			kind:      changeMode,
			directory: -100,
			name:      name,
			follow:    true,
			mode:      0o755,
		}},
		"fchmod": {[6]uint64{7, 0o600}, change{
			kind:      changeMode,
			directory: 7,
			follow:    true,
			mode:      0o600,
		}},
		"fchmodat": {[6]uint64{cwd, name, 0o755}, change{
			kind:      changeMode,
			directory: -100,
			name:      name,
			follow:    true,
			mode:      0o755,
		}},
		"fchmodat2": {[6]uint64{7, name, 0o755, flagNoFollow | flagEmptyPath}, change{
			kind:      changeMode,
			directory: 7,
			name:      name,
			self:      true,
			mode:      0o755,
		}},
		"chown": {[6]uint64{name, 1000, 0xffffffff}, change{
			kind:      changeOwner,
			directory: -100,
			name:      name,
			follow:    true,
			uid:       1000,
			gid:       -1,
		}},
		"lchown": {[6]uint64{name, 1000, 1000}, change{
			kind:      changeOwner,
			directory: -100,
			name:      name,
			uid:       1000,
			gid:       1000,
		}},
		"fchown": {[6]uint64{7, 1000, 1000}, change{
			kind:      changeOwner,
			directory: 7,
			follow:    true,
			uid:       1000,
			gid:       1000,
		}},
		"fchownat": {[6]uint64{7, name, 1, 2, flagNoFollow}, change{
			kind:      changeOwner,
			directory: 7,
			name:      name,
			uid:       1,
			gid:       2,
		}},
		"utime": {[6]uint64{name, times}, change{
			kind:      changeTimes,
			directory: -100,
			name:      name,
			follow:    true,
			times:     times,
			unit:      seconds,
		}},
		"utimes": {[6]uint64{name}, change{
			kind:      changeTimes,
			directory: -100,
			name:      name,
			follow:    true,
			unit:      microseconds,
		}},
		"futimesat": {[6]uint64{7, 0, times}, change{
			kind:      changeTimes,
			directory: 7,
			follow:    true,
			times:     times,
			unit:      microseconds,
		}},
		"utimensat": {[6]uint64{7, 0, times}, change{
			kind:      changeTimes,
			directory: 7,
			follow:    true,
			times:     times,
		}},
	} {
		got, ok := changeOf(call, test.arguments)
		if !ok || got != test.want {
			t.Errorf("%s: %+v %v", call, got, ok)
		}
	}
	for _, call := range notified {
		if _, ok := changeOf(call, [6]uint64{7, name}); !ok {
			t.Error("a notified call without a meaning", call)
		}
	}
	for call, arguments := range map[string][6]uint64{
		"open":      {name},
		"chmod":     {0, 0o755},
		"utimensat": {cwd, 0, times},
		"fchmodat2": {7, name, 0o755, 1},
	} {
		if got, ok := changeOf(call, arguments); ok {
			t.Error("accepted", call, got)
		}
	}
}
