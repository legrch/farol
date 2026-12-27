package handoff

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestParseClosedReceipt(t *testing.T) {
	marker := "{\"schema\":1,\"pid\":42,\"startedAt\":\"2026-10-18T00:00:00.000Z\",\"bootTime\":null,\"processStart\":\"Sun Oct 18 00:00:00 2026\"}\n"
	digest := strings.Repeat("a", 64)
	makeRecord := func(m string) string {
		encoded, _ := json.Marshal(m)
		return fmt.Sprintf(`{"schema":1,"marker":%s,"lastQuitSha256":"%s","stateDevice":"1","stateInode":"2","quitDevice":"3","quitInode":"4"}`, encoded, digest)
	}
	valid := makeRecord(marker)
	expected, quit, err := parseClosedReceipt([]byte(valid))
	want := Expected{StateIdentity: Identity{"1", "2"}, PID: 42, ProcessStart: "Sun Oct 18 00:00:00 2026", StartedAt: "2026-10-18T00:00:00.000Z", LastQuitSHA256: digest}
	if err != nil || expected != want || quit != (Identity{"3", "4"}) {
		t.Fatalf("got %#v, %#v, %v", expected, quit, err)
	}
	cases := map[string]string{
		"missing":               strings.Replace(valid, `,"quitInode":"4"`, "", 1),
		"extra":                 strings.Replace(valid, `"schema":1`, `"schema":1,"extra":1`, 1),
		"duplicate":             strings.Replace(valid, `"schema":1`, `"schema":1,"schema":1`, 1),
		"schema":                strings.Replace(valid, `"schema":1`, `"schema":1.0`, 1),
		"null string":           strings.Replace(valid, `"quitDevice":"3"`, `"quitDevice":null`, 1),
		"number identity":       strings.Replace(valid, `"stateDevice":"1"`, `"stateDevice":1`, 1),
		"noncanonical identity": strings.Replace(valid, `"stateDevice":"1"`, `"stateDevice":"01"`, 1),
		"long identity":         strings.Replace(valid, `"stateDevice":"1"`, `"stateDevice":"`+strings.Repeat("1", 31)+`"`, 1),
		"uppercase digest":      strings.Replace(valid, digest, strings.ToUpper(digest), 1),
		"short digest":          strings.Replace(valid, digest, digest[:63], 1),
		"bad unicode":           strings.Replace(valid, `"quitDevice":"3"`, `"quitDevice":"\ud800"`, 1),
		"too large":             valid + strings.Repeat(" ", 8192),
		"marker too large":      makeRecord(marker[:len(marker)-1] + strings.Repeat(" ", 4096) + "\n"),
		"marker no newline":     makeRecord(strings.TrimSuffix(marker, "\n")),
		"marker two newlines":   makeRecord(marker + "\n"),
		"marker duplicate":      makeRecord(strings.Replace(marker, `"pid":42`, `"pid":42,"pid":42`, 1)),
		"marker extra":          makeRecord(strings.Replace(marker, `"pid":42`, `"pid":42,"x":1`, 1)),
		"marker absent start":   makeRecord(strings.Replace(marker, `,"processStart":"Sun Oct 18 00:00:00 2026"`, "", 1)),
		"impossible date":       makeRecord(strings.Replace(marker, "Oct 18", "Oct 32", 1)),
		"incorrect weekday":     makeRecord(strings.Replace(marker, "Sun Oct", "Mon Oct", 1)),
		"symbolic start":        makeRecord(strings.Replace(marker, "Sun Oct 18 00:00:00 2026", "birth", 1)),
		"blank start":           makeRecord(strings.Replace(marker, "Sun Oct 18 00:00:00 2026", "   ", 1)),
		"marker empty start":    makeRecord(strings.Replace(marker, `"Sun Oct 18 00:00:00 2026"`, `""`, 1)),
		"marker pid low":        makeRecord(strings.Replace(marker, `"pid":42`, `"pid":1`, 1)),
		"marker pid high":       makeRecord(strings.Replace(marker, `"pid":42`, `"pid":2147483648`, 1)),
		"marker timestamp":      makeRecord(strings.Replace(marker, `.000Z`, `Z`, 1)),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			got, identity, err := parseClosedReceipt([]byte(data))
			if err != ErrQuitInvalid || got != (Expected{}) || identity != (Identity{}) {
				t.Fatalf("got %#v, %#v, %v", got, identity, err)
			}
		})
	}
}
