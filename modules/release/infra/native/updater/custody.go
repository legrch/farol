package updater

import (
	"context"
	"os"
	"runtime"
	"time"

	"github.com/legrch/farol/modules/release/app/port"
	"github.com/legrch/farol/modules/release/infra/native/helperroutes"
	"github.com/legrch/farol/modules/release/infra/native/processprobe"
)

// Custody is the updater's native custody (port.UpdaterCustody). Waits is the
// process-wait owner the live admission binds to the predecessor.
type Custody struct{ Waits port.UpdaterWaits }

var _ port.UpdaterCustody = Custody{}

// TakeClosed wraps fd3-6 here and nowhere else and takes the transports; the
// lease stays borrowed.
func (Custody) TakeClosed() (port.UpdaterInput, port.UpdaterChannels, port.UpdaterLease, error) {
	f := closedFiles{
		Request:      os.NewFile(requestFD, "farol-closed-helper-request"),
		ACK:          os.NewFile(ackFD, "farol-closed-helper-ack"),
		Lease:        os.NewFile(leaseFD, "farol-closed-helper-lease"),
		Continuation: os.NewFile(continuationFD, "farol-closed-helper-continuation"),
	}
	input, channels, err := takeClosed(f)
	return input, channels, lease{f.Lease}, err
}

// TakeLive wraps fd3 and fd4 here and nowhere else and takes them.
func (Custody) TakeLive() (port.UpdaterInput, port.UpdaterAck, error) {
	return takeLive(liveFiles{
		Request: os.NewFile(requestFD, "farol-live-helper-request"),
		ACK:     os.NewFile(ackFD, "farol-live-helper-ack"),
	})
}

// Open pins the request's existing helper routes. Only darwin has them.
func (Custody) Open(ctx context.Context, r port.HelperRequest, until time.Time) (port.UpdaterRoutes, error) {
	if runtime.GOOS != "darwin" {
		return nil, port.UpdaterFail(false)
	}
	opened, err := helperroutes.OpenExisting(ctx, r.Home, r.OperationID, *r.InstallLocation, until)
	if err != nil {
		return nil, err
	}
	return routes{opened}, nil
}

func (Custody) AdmitClosed(borrowed port.UpdaterFiles, l port.UpdaterLease, r port.HelperRequest, expected []byte, until time.Time) (port.UpdaterAdmission, error) {
	f, err := files(borrowed)
	held, ok := l.(lease)
	if err != nil || !ok {
		return nil, port.UpdaterFail(false)
	}
	return newClosedAdmission(f, held.file, r, expected, until)
}

func (c Custody) AdmitLive(borrowed port.UpdaterFiles, r port.HelperRequest, expected []byte, until time.Time) (port.UpdaterLiveAdmission, error) {
	f, err := files(borrowed)
	if err != nil {
		return nil, err
	}
	return newLiveAdmission(f, r, expected, until, c.Waits)
}

// Self is this process and a fresh probe bound to it.
func (Custody) Self() (int, port.UpdaterProbe, error) {
	pid := os.Getpid()
	probe, err := processprobe.New(pid)
	if err != nil {
		return pid, nil, err
	}
	return pid, probe, nil
}
