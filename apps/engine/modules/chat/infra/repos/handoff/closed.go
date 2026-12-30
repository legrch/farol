package handoff

import (
	"context"
	"crypto/sha256"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// closedInspectionStage contains only position, stage and exact canonical digest,
// never a retirement receipt, Turn origin, prompt, result body or cleanup proof.
type closedInspectionStage struct {
	Index  int
	Stage  handoff.Stage
	Digest [32]byte
}

// This private scanner facade cannot publish or poison. Reuse the canonical
// scanner's complete transition/reuse/build policy without its native write-on-
// uncertainty path. Its uncertainty state exists only in this local scan owner.
type closedInspectionReader struct {
	readRecord func(context.Context, int) ([]byte, bool, error)
}

func (r closedInspectionReader) read(ctx context.Context, index int) ([]byte, bool, error) {
	return r.readRecord(ctx, index)
}
func (closedInspectionReader) append(context.Context, int, []byte) error { return fail(Refused, false) }
func (closedInspectionReader) prepare(context.Context, int, []byte) (staged, error) {
	return nil, fail(Refused, false)
}
func (closedInspectionReader) close() error  { return nil }
func (closedInspectionReader) poison() error { return fail(Unavailable, false) }

type closedInspectionChain struct {
	head   *handoff.Head
	stages []closedInspectionStage
}

func closedInspectionEmptyChainScan(ctx context.Context, roots Roots, read func(context.Context, int) ([]byte, bool, error)) (closedInspectionChain, error) {
	s := &owner{roots: roots, disk: closedInspectionReader{readRecord: read}}
	stages := make([]closedInspectionStage, 0)
	head, _, _, err := s.scanEach(ctx, func(r handoff.Record) error {
		if len(r.Receipt.Write.Turns) != 0 {
			return fail(Refused, false)
		}
		raw, err := s.encode(r)
		if err != nil {
			return err
		}
		stages = append(stages, closedInspectionStage{Index: len(stages) + 1, Stage: r.Stage, Digest: sha256.Sum256(raw)})
		return nil
	})
	if err != nil {
		return closedInspectionChain{}, err
	}
	if head == nil || head.Record == nil || !head.EmptyRetirementChain {
		return closedInspectionChain{}, fail(Refused, false)
	}
	return closedInspectionChain{head: head, stages: stages}, nil
}

func closedInspectionScan(ctx context.Context, roots Roots, scope journal.Scope, read func(context.Context, int) ([]byte, bool, error)) (*handoff.Head, error) {
	chain, err := closedInspectionEmptyChainScan(ctx, roots, read)
	if err != nil {
		return nil, err
	}
	head := chain.head
	if head == nil || head.Record == nil || !head.EmptyRetirementChain || head.Record.Stage != handoff.Consumed || head.Record.Consumption == nil || head.Record.Consumption.Next != scope {
		return nil, fail(Refused, false)
	}
	return head, nil
}

func copyClosedInspectionHead(head *handoff.Head) *handoff.Head {
	if head == nil {
		return nil
	}
	copy := *head
	if head.Record != nil {
		record := handoff.CopyRecord(*head.Record)
		copy.Record = &record
	}
	return &copy
}
