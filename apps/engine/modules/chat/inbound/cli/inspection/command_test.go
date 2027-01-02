package inspection

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	inspectionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func TestBoundRecorderReachesItsService(t *testing.T) {
	records := inspectionsvc.New(inspectionsvc.Deps{Profiles: unqualified{}})
	var deps Deps
	Bind(&deps, func(reply func(recovery.Acknowledgement) error) inspectionsvc.Recorder {
		return inspectionsvc.For(records, reply)
	})
	err := deps.Record(context.Background(), inspectionsvc.RecordTerminalCommand{}, nil)
	if err != domain.ErrHandoffInvalid {
		t.Fatal(err)
	}
}

// The claim runs in a child process, whose descriptor 3 is the pipe it is given.
func TestInheritedClaimsDescriptorThree(t *testing.T) {
	const child = "FAROL_TEST_INHERITED"
	if os.Getenv(child) != "" {
		claimed, err := Inherited()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := claimed.Read(time.Now().Add(time.Minute), 16)
		if err != nil || string(raw) != "confirmed" {
			t.Fatal(string(raw), err)
		}
		return
	}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	command := exec.Command(os.Args[0], "-test.run=^TestInheritedClaimsDescriptorThree$")
	command.Env = append(os.Environ(), child+"=1")
	command.ExtraFiles = []*os.File{read}
	if _, err := write.WriteString("confirmed"); err != nil {
		t.Fatal(err)
	}
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

// unqualified qualifies no profile, so the record goes no further.
type unqualified struct{}

func (unqualified) Qualify(recovery.RecoveryProfile) (clientport.QualifiedRecoveryProfile, error) {
	return nil, domain.ErrHandoffInvalid
}
