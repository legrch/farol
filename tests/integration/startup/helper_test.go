//go:build darwin || linux

package startup_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	updaterapp "github.com/legrch/farol/apps/engine/modules/release/app/services/updater"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/inbound/cli/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/channel"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	native "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// This reexecuted test process exercises the owned command and its pipes.
// The callback stops at permission to continue and never installs a bundle.
func runContractHelper() int {
	mode := os.Getenv("FAROL_TEST_HELPER_MODE")
	if mode != "ok" && mode != "stale-ack" {
		return 80
	}
	observed := false
	cmd := updater.NewOwned(updater.OwnedDependencies{
		Now: time.Now,
		Closed: func(parent context.Context, _ updaterapp.ClosedCommand) (*updaterapp.ClosedResult, error) {
			ctx, cancel := context.WithTimeout(parent, 5*time.Second)
			defer cancel()
			until, _ := ctx.Deadline()
			request, channels, held, err := (native.OwnedCustody{}).TakeClosed()
			if err != nil {
				return nil, err
			}
			var outcome updaterdomain.Outcome
			err = held.Borrow(func() error {
				lease, err := contractDescriptors(os.Getenv("FAROL_TEST_HELPER_ROOT"))
				if err != nil {
					return err
				}
				data, err := request.Read(ctx, until)
				if err != nil {
					return err
				}
				service, err := protocolapp.Bind(ctx, data, inputapp.NewRequests(input.JSONDecoder{}), protocolapp.Codecs{Protocol: protocol.JSONCodec{}})
				if err != nil {
					return err
				}
				parsed, err := service.Request(ctx, protocolapp.RequestQuery{})
				if err != nil || parsed.Request.LeaseIdentity == nil || *parsed.Request.LeaseIdentity != lease {
					return errors.New("request does not identify inherited promotion lease")
				}
				id := parsed.Request.OperationID
				ack, err := service.BuildHandoff(ctx, protocolapp.BuildHandoffQuery{Phase: protocolapp.ClosedPredecessorReady})
				if err != nil {
					return err
				}
				if mode == "stale-ack" {
					other := strings.Repeat("f", 32)
					field := []byte(`"operationId":"` + id + `"`)
					if other == id || bytes.Count(ack.Frame, field) != 1 {
						return errors.New("cannot separate stale operation")
					}
					ack.Frame = bytes.Replace(ack.Frame, field, []byte(`"operationId":"`+other+`"`), 1)
				}
				if err := channels.Emit(ctx, until, ack.Frame); err != nil {
					return err
				}
				frame, err := channels.AwaitContinue(ctx, until)
				if mode == "stale-ack" {
					var reason *channel.Failure
					if !errors.As(err, &reason) || reason.Code != "helper_channels_continue_empty" || reason.Uncertain || reason.CleanupUnconfirmed || len(frame) != 0 || ctx.Err() != nil {
						return errors.New("expected empty continuation EOF after stale ACK")
					}
					outcome = updaterdomain.Lost(id)
					return nil
				}
				if err != nil {
					return err
				}
				if _, err := service.ValidateContinuation(ctx, protocolapp.ValidateContinuationQuery{Frame: frame}); err != nil {
					return err
				}
				outcome = updaterdomain.Executed(id, "verified", "")
				return nil
			})
			if err = errors.Join(err, request.Close(), channels.Close()); err != nil {
				return nil, err
			}
			observed = true
			return &updaterapp.ClosedResult{Outcome: outcome}, nil
		},
	})
	exit := cmd.Run(nil, os.Stdin, os.Stdout, os.Stderr)
	// A generic command failure also maps to 79. Require the exact EOF proof.
	if !observed {
		return 85
	}
	return exit
}

func contractDescriptors(root string) (release.HelperIdentity, error) {
	var lease release.HelperIdentity
	for fd, name := range map[int]string{5: "promotion.lease", 7: "access", 8: "drain", 9: "Applications"} {
		var named unix.Stat_t
		if err := unix.Lstat(filepath.Join(root, name), &named); err != nil {
			return lease, err
		}
		actual, err := descriptor.Stat(fd)
		if err != nil || !descriptor.Same(actual, named) {
			return lease, errors.New("unexpected inherited descriptor")
		}
		if fd == 5 {
			lease = release.HelperIdentity{Device: strconv.FormatUint(uint64(actual.Dev), 10), Inode: strconv.FormatUint(actual.Ino, 10)}
		}
	}
	return lease, nil
}
