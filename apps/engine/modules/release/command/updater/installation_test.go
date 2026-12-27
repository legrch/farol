//go:build darwin || linux

package updater

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	domain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

var installationRequest = domain.Installation{
	Source:         release.Build{Version: "0.1.0-owner.beta.1", BuildID: strings.Repeat("1", 64), Digest: strings.Repeat("2", 64)},
	Target:         release.Build{Version: "0.2.0-owner.beta.1", BuildID: strings.Repeat("3", 64), Digest: strings.Repeat("4", 64)},
	RecoveryParent: "/recovery", ArchivePath: "/archive.zip", Manifest: []byte("{}"),
}

var installationArgs = []string{"--input", "/request.json", "--sha256", strings.Repeat("a", 64)}

const (
	recoveryID       = "22222222222222222222222222222222"
	recoveryMembers  = `"recoveryId":"` + recoveryID + `","recoveryLocation":"/recovery/farol-closed-pair-` + recoveryID + `"`
	preparedLine     = `{"schema":"farol.closed-update-progress/1","stage":"prepared",` + recoveryMembers + "}\n"
	quittingLine     = `{"schema":"farol.closed-update-progress/1","stage":"quitting"}` + "\n"
	resultLine       = `{"schema":"farol.closed-update-result/2","status":`
	personalLocation = "/Users/somebody/private"
)

func requestMembers() string {
	return `"buildId":"` + installationRequest.Target.BuildID + `","artifactSha256":"` + installationRequest.Target.Digest + `"`
}

func installed() *delivery.ApplyResult {
	return &delivery.ApplyResult{RecoveryID: recoveryID, Operation: release.Operation{ID: testID, Source: installationRequest.Source, Target: installationRequest.Target},
		Helper: release.HelperSelfIdentity{PID: 42, ProcessStart: "fixture"}}
}

// scripted is one invocation that answers got and err after it was prepared.
func scripted(t *testing.T, prepared bool, got *delivery.ApplyResult, err error) InstallationDependencies {
	return InstallationDependencies{
		Open: func(path, digest string) (domain.Installation, error) {
			if path != installationArgs[1] || digest != installationArgs[3] {
				t.Fatal("another request", path, digest)
			}
			return installationRequest, nil
		},
		ID: func() string { return recoveryID },
		Run: func(ctx context.Context, request domain.Installation, cmd delivery.ApplyCommand) (*delivery.ApplyResult, error) {
			until, bounded := ctx.Deadline()
			if left := time.Until(until); !bounded || left > domain.PreflightBudget+domain.QuitWait+domain.EntryBudget || left < domain.QuitWait {
				t.Fatal("budget", left)
			}
			if request.Target != installationRequest.Target || cmd.RecoveryID != recoveryID || cmd.Source != request.Source || cmd.Path != request.ArchivePath || cmd.Session == nil {
				t.Fatal("crossed request")
			}
			if prepared {
				cmd.Report(domain.Prepared)
				cmd.Report(domain.Quitting)
			}
			return got, err
		},
	}
}

func TestInstallationReportsOneResult(t *testing.T) {
	other := func(change func(*delivery.ApplyResult)) *delivery.ApplyResult {
		got := installed()
		change(got)
		return got
	}
	lines := preparedLine + quittingLine
	failed := func(status, code, recovery string) string {
		return resultLine + `"` + status + `","code":"` + code + `",` + requestMembers() + recovery + "}\n"
	}
	for _, tc := range []struct {
		name     string
		prepared bool
		got      *delivery.ApplyResult
		err      error
		code     int
		out      string
	}{
		{"replaced", true, installed(), nil, 0, lines + resultLine + `"verified_closed","operationId":"` + testID + `",` + requestMembers() + "," + recoveryMembers + "}\n"},
		{"refused before it was prepared", false, nil, deliverydomain.Refuse(deliverydomain.PromotionBusy), 2, failed("refused", "UPDATE_PROMOTION_BUSY", "")},
		{"refused after it was prepared", true, nil, deliverydomain.Refuse(deliverydomain.SourceChanged), 2, lines + failed("refused", "UPDATE_SOURCE_CHANGED", ","+recoveryMembers)},
		{"unknown", true, nil, deliverydomain.Uncertain(deliverydomain.ExitUnconfirmed), 3, lines + failed("unknown", string(deliverydomain.ExitUnconfirmed), ","+recoveryMembers)},
		{"an error with a private text", false, nil, errors.New(personalLocation), 2, failed("refused", "UPDATE_SUPERVISOR_FAILED", "")},
		{"no result", true, nil, nil, 3, lines + failed("unknown", "UPDATE_SUPERVISOR_FAILED", ","+recoveryMembers)},
		{"another target", true, other(func(r *delivery.ApplyResult) { r.Operation.Target.Digest = r.Operation.Source.Digest }), nil, 3, lines + failed("unknown", "UPDATE_SUPERVISOR_FAILED", ","+recoveryMembers)},
		{"another recovery", true, other(func(r *delivery.ApplyResult) { r.RecoveryID = testID }), nil, 3, lines + failed("unknown", "UPDATE_SUPERVISOR_FAILED", ","+recoveryMembers)},
		{"no helper", true, other(func(r *delivery.ApplyResult) { r.Helper.PID = 0 }), nil, 3, lines + failed("unknown", "UPDATE_SUPERVISOR_FAILED", ","+recoveryMembers)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out output
			code := NewInstallation(scripted(t, tc.prepared, tc.got, tc.err)).Run(installationArgs, untouched{t}, &out, io.Discard)
			if code != tc.code || out.String() != tc.out {
				t.Fatalf("%d\n got %s\nwant %s", code, out.String(), tc.out)
			}
		})
	}
}

func TestInstallationWithoutARequestRunsNothing(t *testing.T) {
	d := InstallationDependencies{
		Open: func(string, string) (domain.Installation, error) {
			return domain.Installation{}, deliverydomain.Refuse(deliverydomain.IdentitiesInvalid)
		},
		ID: func() string { t.Fatal("an ID"); return "" },
		Run: func(context.Context, domain.Installation, delivery.ApplyCommand) (*delivery.ApplyResult, error) {
			t.Fatal("ran")
			return nil, nil
		},
	}
	c := NewInstallation(d)
	var out output
	if code := c.Run(installationArgs, untouched{t}, &out, io.Discard); code != 2 || out.String() != resultLine+`"refused","code":"UPDATE_SELECTED_IDENTITIES_INVALID"}`+"\n" {
		t.Fatal(code, out.String())
	}
	for name, args := range map[string][]string{
		"none": nil, "allow": {"--allow"}, "order": {"--sha256", installationArgs[3], "--input", "/request.json"},
		"uppercase digest": {"--input", "/request.json", "--sha256", strings.Repeat("A", 64)}, "more": append(append([]string{}, installationArgs...), "x"),
	} {
		var out, diagnostics output
		if code := c.Run(args, untouched{t}, &out, &diagnostics); code != 2 || out.Len() != 0 || diagnostics.String() != installationUsage {
			t.Fatal(name, code, out.String(), diagnostics.String())
		}
	}
	var usage, diagnostics output
	if code := c.Run([]string{"--help"}, untouched{t}, &usage, &diagnostics); code != 0 || usage.String() != installationUsage || diagnostics.Len() != 0 {
		t.Fatal(code, usage.String())
	}
}

func TestInstallationSurvivesItsOwnPanic(t *testing.T) {
	d := scripted(t, false, nil, nil)
	d.Run = func(context.Context, domain.Installation, delivery.ApplyCommand) (*delivery.ApplyResult, error) {
		panic(personalLocation)
	}
	var out output
	if code := NewInstallation(d).Run(installationArgs, untouched{t}, &out, io.Discard); code != 3 || out.String() != resultLine+`"unknown","code":"UPDATE_SUPERVISOR_FAILED",`+requestMembers()+"}\n" {
		t.Fatal(code, out.String())
	}
}

// A reader that went away or stopped reading changes nothing of the update. Its
// exit code says that the result was not reported.
func TestInstallationGoesOnWithoutAReader(t *testing.T) {
	ran := false
	d := scripted(t, true, installed(), nil)
	run := d.Run
	d.Run = func(ctx context.Context, request domain.Installation, cmd delivery.ApplyCommand) (*delivery.ApplyResult, error) {
		got, err := run(ctx, request, cmd)
		ran = true
		return got, err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if code := NewInstallation(d).Run(installationArgs, untouched{t}, writer, io.Discard); code != 3 || !ran {
		t.Fatal(code, ran)
	}
}

type shortWriter struct{ writes int }

func (w *shortWriter) Write(line []byte) (int, error) { w.writes++; return len(line) - 1, nil }

func TestReportStopsAtTheFirstLostLine(t *testing.T) {
	var short shortWriter
	r := &report{out: &short, wait: time.Second}
	r.write("one")
	r.write("two")
	if !r.lost || short.writes != 1 {
		t.Fatal(r.lost, short.writes)
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	stalled := &report{out: writer, wait: 20 * time.Millisecond}
	begin := time.Now()
	stalled.write("one")
	stalled.write("two")
	if !stalled.lost || time.Since(begin) > 2*time.Second {
		t.Fatal(stalled.lost, time.Since(begin))
	}
}
