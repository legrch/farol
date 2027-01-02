package main

import (
	"reflect"
	"testing"
)

func TestSignalSequence(t *testing.T) {
	q := fixtureRequest()
	cases := []struct {
		name   string
		stage  string
		result response
		uid    uint32
		uidOK  bool
		want   string
		kills  int
	}{
		{"term", "", response{}, q.UID, true, "sent", 1},
		{"kill", "", response{}, q.UID, true, "sent", 1},
		{"initial absent", "inspect1", response{Status: "absent"}, q.UID, true, "absent", 0},
		{"initial denied", "inspect1", response{
			Status: "unreadable",
			Reason: "INSPECTION_PERMISSION_DENIED",
		}, q.UID, true, "refused", 0},
		{"caller uid", "", response{}, 502, true, "refused", 0},
		{"elevated caller", "", response{}, q.UID, false, "refused", 0},
		{"exec phase one", "command1", response{
			Status: "refused",
			Reason: "COMMAND_MISMATCH",
		}, q.UID, true, "refused", 0},
		{"second absent", "inspect2", response{Status: "absent"}, q.UID, true, "absent", 0},
		{"second unreadable", "inspect2", response{Status: "unreadable"}, q.UID, true, "refused", 0},
		{"exec phase two", "command2", response{
			Status: "refused",
			Reason: "COMMAND_MISMATCH",
		}, q.UID, true, "refused", 0},
		{"argv denied", "command2", response{
			Status: "unreadable",
			Reason: "INSPECTION_PERMISSION_DENIED",
		}, q.UID, true, "refused", 0},
		{"kill denied", "kill", response{
			Status: "refused",
			Reason: "SIGNAL_PERMISSION_DENIED",
		}, q.UID, true, "refused", 1},
		{"kill unknown", "kill", response{
			Status: "unknown",
			Reason: "SIGNAL_OUTCOME_UNKNOWN",
		}, q.UID, true, "unknown", 1},
		{"kill absent", "kill", response{Status: "absent"}, q.UID, true, "absent", 1},
	}
	for _, field := range []string{"pid", "uid", "token"} {
		changed := present(q)
		switch field {
		case "pid":
			changed.PID++
		case "uid":
			changed.UID++
		case "token":
			changed.Token, _ = lifetimeToken(testBoot, 1_700_000_000, 123457)
		}
		for _, stage := range []string{"inspect1", "inspect2"} {
			cases = append(cases, struct {
				name   string
				stage  string
				result response
				uid    uint32
				uidOK  bool
				want   string
				kills  int
			}{field + stage, stage, changed, q.UID, true, "refused", 0})
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			current := q
			if tc.name == "kill" {
				current.Signal = "SIGKILL"
			}
			var events []string
			inspections, commands, kills := 0, 0, 0
			inspect := func(pid int) response {
				if pid != q.PID {
					t.Fatal("inspected another PID")
				}
				inspections++
				stage := "inspect" + string(rune('0'+inspections))
				events = append(events, stage)
				if tc.stage == stage {
					return tc.result
				}
				return present(q)
			}
			command := func(got request) response {
				if got != current {
					t.Fatal("changed command scope")
				}
				commands++
				stage := "command" + string(rune('0'+commands))
				events = append(events, stage)
				if tc.stage == stage {
					return tc.result
				}
				return response{Status: "present"}
			}
			uid := func() (uint32, bool) { events = append(events, "uid"); return tc.uid, tc.uidOK }
			kill := func(pid int, signal string) response {
				kills++
				events = append(events, "kill")
				if pid != q.PID || signal != current.Signal {
					t.Fatal("changed signal target")
				}
				if tc.stage == "kill" {
					return tc.result
				}
				return response{Status: "sent"}
			}
			p := ports{
				supported: true,
				inspect:   inspect,
				signal:    func(r request) response { return checkedSignal(r, inspect, uid, command, kill) },
			}
			got := execute(current, p)
			if got.Status != tc.want || kills != tc.kills {
				t.Fatalf("got %+v, kills %d, events %v", got, kills, events)
			}
			if kills > 0 && !reflect.DeepEqual(events, []string{"inspect1", "uid", "command1", "inspect2", "command2", "kill"}) {
				t.Fatalf("bad boundary sequence: %v", events)
			}
		})
	}
}

// Synthetic kernel snapshots exercise the complete native authorization path;
// the kill port counts calls and never sends an OS signal.
func TestStopProofTable(t *testing.T) {
	q := fixtureRequest()
	argv := func(app, profile string) []byte {
		return procArgs(q.Executable, q.Executable, app, "--farol-dev-user-data-dir="+profile)
	}
	review := "/fixture/Library/Application Support/Farol Dev Review/disposable/Farol Dev"
	type proof struct {
		observed   response
		executable string
		raw        []byte
		unreadable bool
	}
	cases := []struct {
		name   string
		change func(*proof)
		want   string
		kills  int
	}{
		{"all proved", func(*proof) {}, "sent", 1},
		{"kernel executable mismatch", func(p *proof) { p.executable = "/other" + electronSuffix }, "refused", 0},
		{"kernel executable unreadable", func(p *proof) { p.executable = "" }, "refused", 0},
		{"argv unreadable", func(p *proof) { p.raw = nil }, "refused", 0},
		{"argv permission denied", func(p *proof) { p.unreadable = true }, "refused", 0},
		{"argv executable mismatch", func(p *proof) {
			p.raw = procArgs("/other"+electronSuffix, q.Executable, q.AppPath, "--farol-dev-user-data-dir="+q.ProfilePath)
		}, "refused", 0},
		{"entrypoint mismatch", func(p *proof) { p.raw = argv("/other/"+relativeAppPath, q.ProfilePath) }, "refused", 0},
		{"entrypoint unreadable", func(p *proof) { p.raw = argv("", q.ProfilePath) }, "refused", 0},
		{"relative entrypoint", func(p *proof) { p.raw = argv(relativeAppPath, q.ProfilePath) }, "refused", 0},
		{"profile mismatch forged marker", func(p *proof) { p.raw = argv(q.AppPath, review) }, "refused", 0},
		{"profile unreadable", func(p *proof) { p.raw = argv(q.AppPath, "") }, "refused", 0},
		{"profile missing", func(p *proof) { p.raw = procArgs(q.Executable, q.Executable, q.AppPath) }, "refused", 0},
		{"duplicate profile", func(p *proof) {
			p.raw = procArgs(q.Executable, q.Executable, q.AppPath, "--farol-dev-user-data-dir="+q.ProfilePath, "--farol-dev-user-data-dir="+review)
		}, "refused", 0},
		{"renamed title erased argv", func(p *proof) { p.raw = procArgs(q.Executable, "Farol Dev", "", "") }, "refused", 0},
		{"pid mismatch", func(p *proof) { p.observed.PID++ }, "refused", 0},
		{"pid unreadable", func(p *proof) { p.observed.PID = 0 }, "refused", 0},
		{"uid mismatch", func(p *proof) { p.observed.UID++ }, "refused", 0},
		{"uid unreadable", func(p *proof) { p.observed.UID = 0 }, "refused", 0},
		{"identity unreadable", func(p *proof) { p.observed = response{Status: "unreadable"} }, "refused", 0},
		{"start mismatch", func(p *proof) { p.observed.Token, _ = lifetimeToken(testBoot, 1700000000, 123457) }, "refused", 0},
		{"boot mismatch", func(p *proof) {
			p.observed.Token, _ = lifetimeToken("22345678-1234-1234-1234-123456789abc", 1700000000, 123456)
		}, "refused", 0},
		{"boot/start unreadable", func(p *proof) { p.observed.Token = "" }, "refused", 0},
	}
	for _, selected := range []string{q.ProfilePath, review} {
		for _, tc := range cases {
			t.Run(selected+"/"+tc.name, func(t *testing.T) {
				current := q
				current.ProfilePath = selected
				p := proof{
					observed:   present(current),
					executable: q.Executable,
					raw:        argv(q.AppPath, selected),
				}
				tc.change(&p)
				// Exercise the ordinary/review pair in BOTH directions.
				if tc.name == "profile mismatch forged marker" && selected == review {
					p.raw = argv(q.AppPath, q.ProfilePath)
				}
				kills := 0
				inspect := func(int) response { return p.observed }
				command := func(r request) response {
					if p.unreadable {
						return response{
							Status: "unreadable",
							Reason: "INSPECTION_PERMISSION_DENIED",
						}
					}
					return inspectProcessCommand(p.executable, p.raw, r)
				}
				ports := ports{
					supported: true,
					inspect:   inspect,
					signal: func(r request) response {
						return checkedSignal(r, inspect, func() (uint32, bool) { return q.UID, true }, command, func(int, string) response { kills++; return response{Status: "sent"} })
					},
				}
				got := execute(current, ports)
				if got.Status != tc.want || kills != tc.kills {
					t.Fatalf("status=%s kills=%d; want %s/%d", got.Status, kills, tc.want, tc.kills)
				}
			})
		}
	}
}
