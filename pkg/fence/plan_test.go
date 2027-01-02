package fence

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func samplePlan() Plan {
	return Plan{
		Executable: Pin{
			Path:   "/usr/bin/bash",
			SHA256: strings.Repeat("a", 64),
		},
		Arguments:   []string{"-c", "true"},
		Environment: []string{"LANG=C"},
		Cwd:         "/work/project/src",
		System:      []string{"/usr"},
		Files: []File{{
			Path:  "/dev/null",
			Write: true,
		}},
		Roots: []Tree{{
			Path:   "/work/project",
			Device: 1,
			Inode:  2,
			Access: Write,
		}, {
			Path:   "/work/tools",
			Device: 1,
			Inode:  3,
			Access: Read,
		}},
		Scratch: Tree{
			Path:   "/tmp/farol-shell-1",
			Device: 1,
			Inode:  4,
			Access: Private,
		},
		Shields: []Shield{{Path: "/home/owner/.farol"}, {Path: "/opt/farol/farol", WriteOnly: true}},
		Budget:  time.Minute,
	}
}

func TestPlanCheckRefusesWhatTheKernelCannotEnforce(t *testing.T) {
	if err := samplePlan().check(); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		change func(*Plan)
		reason string
	}{
		"no pin":                 {func(p *Plan) { p.Executable.SHA256 = "aa" }, Admission},
		"relative executable":    {func(p *Plan) { p.Executable.Path = "bash" }, Admission},
		"no budget":              {func(p *Plan) { p.Budget = 0 }, Admission},
		"no root":                {func(p *Plan) { p.Roots = nil }, Admission},
		"no system":              {func(p *Plan) { p.System = nil }, Admission},
		"broken text":            {func(p *Plan) { p.Arguments = []string{"\xff"} }, Admission},
		"nul":                    {func(p *Plan) { p.Environment = []string{"A=\x00"} }, Admission},
		"long arguments":         {func(p *Plan) { p.Arguments = []string{strings.Repeat("a", maximumArguments+1)} }, Admission},
		"cwd outside":            {func(p *Plan) { p.Cwd = "/work/projects" }, Cwd},
		"unmeasured root":        {func(p *Plan) { p.Roots[0].Inode = 0 }, Confined},
		"unknown access":         {func(p *Plan) { p.Roots[0].Access = "all" }, Confined},
		"root is the system":     {func(p *Plan) { p.Roots[0].Path, p.Cwd = "/usr", "/usr" }, Confined},
		"unclean root":           {func(p *Plan) { p.Roots[0].Path = "/work/../project" }, Confined},
		"scratch in a root":      {func(p *Plan) { p.Scratch.Path = "/work/project/tmp" }, Confined},
		"executable scratch":     {func(p *Plan) { p.Scratch.Access = Write }, Confined},
		"shield in a root":       {func(p *Plan) { p.Shields[0].Path = "/work/tools/state" }, Confined},
		"root in a shield":       {func(p *Plan) { p.Shields[0].Path = "/work" }, Confined},
		"shield in the system":   {func(p *Plan) { p.Shields[0].Path = "/usr/state" }, Confined},
		"shield is a file":       {func(p *Plan) { p.Files = append(p.Files, File{Path: "/home/owner/.farol/key"}) }, Confined},
		"writable engine":        {func(p *Plan) { p.Shields[1].Path = "/work/project/farol" }, Confined},
		"shield without a place": {func(p *Plan) { p.Shields[0].Path = "" }, Confined},
	} {
		p := samplePlan()
		test.change(&p)
		var refused *Refusal
		if err := p.check(); !errors.As(err, &refused) || refused.Reason != test.reason {
			t.Error(name, err)
		}
	}
	// The engine's own image may be read, not changed.
	p := samplePlan()
	p.Shields[1].Path = "/work/tools/farol"
	if err := p.check(); err != nil {
		t.Fatal("a readable image refused", err)
	}
}

func TestPlanWritableTreesAreTheApprovedOnes(t *testing.T) {
	p := samplePlan()
	if got := p.writable(); len(got) != 2 || got[0].Path != p.Scratch.Path || got[1].Path != "/work/project" {
		t.Fatal(got)
	}
	p.Roots[0].Access = Read
	if got := p.writable(); len(got) != 1 {
		t.Fatal("a read root became writable", got)
	}
}

func TestNestedMountsAreFound(t *testing.T) {
	trees := []Tree{{Path: "/work/my project"}}
	const head = "22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw\n"
	for table, want := range map[string]bool{
		head: false,
		"":   true,
		head + "30 22 8:2 / /work rw - ext4 /dev/sdb rw\n":                       false,
		head + "30 22 8:2 / /work/my\\040project rw - ext4 /dev/sdb rw\n":        false,
		head + "30 22 8:2 / /work/my\\040project/inner rw - ext4 /dev/sdb rw\n":  true,
		head + "30 22 8:2 / /work/my\\040projects/inner rw - ext4 /dev/sdb rw\n": false,
		head + "30 22 8:2 / /work/bad\\9 rw - ext4 /dev/sdb rw\n":                true,
		head + "short\n": true,
	} {
		if got := nested(table, trees); got != want {
			t.Errorf("%q: %v", table, got)
		}
	}
}

func TestFrameRoundTripAndBounds(t *testing.T) {
	var buffer bytes.Buffer
	if err := writeFrame(&buffer, samplePlan()); err != nil {
		t.Fatal(err)
	}
	var got Plan
	if err := readFrame(&buffer, &got); err != nil || !reflect.DeepEqual(got, samplePlan()) {
		t.Fatal(got, err)
	}
	for _, raw := range [][]byte{nil, {0, 0}, {0, 0, 0, 0}, {255, 255, 255, 255}, {0, 0, 0, 5, '{'}, {0, 0, 0, 1, '{'}} {
		if readFrame(bytes.NewReader(raw), &got) == nil {
			t.Error("accepted", raw)
		}
	}
}
