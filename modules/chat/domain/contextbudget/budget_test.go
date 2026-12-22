package contextbudget_test

import (
	"errors"
	"reflect"
	"testing"

	cb "github.com/legrch/farol/modules/chat/domain/contextbudget"
)

func TestAllBudgetDimensionsAndReservationsAreEnforced(t *testing.T) {
	s := sourceFixture(1)
	ref := sourceReference(t, s)
	all := selectWindow(t, s, roomy())
	usage := all.Usage
	for _, dimension := range []string{"bytes", "codepoints", "tokens"} {
		t.Run(dimension, func(t *testing.T) {
			p := roomy()
			switch dimension {
			case "bytes":
				p.Limit.Bytes = usage.Bytes + 11
				p.Reserve.Bytes = 11
			case "codepoints":
				p.Limit.CodePoints = usage.CodePoints + 11
				p.Reserve.CodePoints = 11
			case "tokens":
				p.Limit.EstimatedTokens = usage.EstimatedTokens + 11
				p.Reserve.EstimatedTokens = 11
			}
			w, err := cb.Select(s, ref, p, runeEstimate{})
			if err != nil || !reflect.DeepEqual(w.Events, all.Events) {
				t.Fatalf("exact budget failed: %v", err)
			}
			switch dimension {
			case "bytes":
				p.Reserve.Bytes++
			case "codepoints":
				p.Reserve.CodePoints++
			case "tokens":
				p.Reserve.EstimatedTokens++
			}
			_, err = cb.Select(s, ref, p, runeEstimate{})
			if !errors.Is(err, cb.RequiredTooLarge) {
				t.Fatalf("required overflow got %v", err)
			}
		})
	}
	for _, p := range []cb.Policy{{}, {Limit: cb.Metrics{1, 1, 1}, Reserve: cb.Metrics{1, 0, 0}}, {Limit: cb.Metrics{cb.MaxWindowBytes + 1, 10, 10}}, {Limit: cb.Metrics{10, 10, 10}, Reserve: cb.Metrics{-1, 0, 0}}} {
		if _, err := cb.Select(s, ref, p, runeEstimate{}); !errors.Is(err, cb.Invalid) {
			t.Fatalf("invalid policy got %v", err)
		}
	}
	for _, e := range []cb.Estimator{badEstimate{err: errors.New("estimator unavailable")}, badEstimate{n: -1}, badEstimate{n: cb.MaxSourceBytes + 1}} {
		if _, err := cb.Select(s, ref, roomy(), e); !errors.Is(err, cb.EstimateFailed) {
			t.Fatalf("estimator failure got %v", err)
		}
	}
}

func TestSummaryRejectsMalformedUTF8(t *testing.T) {
	s := sourceFixture(3)
	w := selectWindow(t, s, roomy())
	summary := cb.Summary{Source: w.Source, PromptVersion: "summary-v1", Trust: cb.Untrusted, Text: string([]byte{0xff})}
	if _, err := cb.WithSummary(w, summary, roomy(), runeEstimate{}); !errors.Is(err, cb.Invalid) {
		t.Fatalf("malformed summary got %v, want %v", err, cb.Invalid)
	}
}
