//go:build unix

// Package health reads the owned tunnel's loopback endpoint: its readiness, its
// health report and its poll counters. A report is parsed to detached facts;
// nothing here judges them or keeps what it did not name.
package health

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

const (
	probeTimeout       = time.Second
	maximumHealthBytes = 64 * 1024
	maximumCount       = 1<<53 - 1
)

// probes reaches only the loopback locator of the owned tunnel: no proxy, no
// redirect and no connection that a replacement on the same port could inherit.
var probes = &http.Client{
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Get is one bounded request; the body is read only for a success.
func Get(ctx context.Context, url string, limit int64) (body []byte, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false
	}
	response, err := probes.Do(request)
	if err != nil {
		return nil, false
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, false
	}
	if limit == 0 {
		return nil, true
	}
	body, err = io.ReadAll(io.LimitReader(response.Body, limit+1))
	return body, err == nil && int64(len(body)) <= limit
}

// ProbeReady is one readiness request.
func ProbeReady(ctx context.Context, url string) bool {
	_, ok := Get(ctx, url, 0)
	return ok
}

// Read is one read of the health report, nil when it gives nothing.
func Read(ctx context.Context, base string) *connection.Sample {
	body, ok := Get(ctx, base+"/health?details=true", maximumHealthBytes)
	if !ok {
		return nil
	}
	return parseHealth(body)
}

// fields is one JSON object of the report. A missing name and a null one read
// the same; only booleans tell them apart, through has.
type fields map[string]any

func (f fields) has(name string) bool {
	_, ok := f[name]
	return ok
}

func (f fields) object(name string) fields {
	value, _ := f[name].(map[string]any)
	return value
}

func (f fields) number(name string) (float64, bool) {
	text, ok := f[name].(json.Number)
	if !ok {
		return 0, false
	}
	// Out of range reads as infinity, which every bound below refuses.
	value, _ := strconv.ParseFloat(string(text), 64)
	return value, true
}

func (f fields) boolean(name string) (bool, bool) {
	value, ok := f[name].(bool)
	return value, ok
}

// optional is a boolean that may be left out, but not null.
func (f fields) optional(name string) (bool, bool) {
	if !f.has(name) {
		return false, true
	}
	return f.boolean(name)
}

func (f fields) word(name string, words ...string) (string, bool) {
	value, ok := f[name].(string)
	return value, ok && slices.Contains(words, value)
}

var identifierText = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func (f fields) identifier(name string, limit int) (string, bool) {
	value, ok := f[name].(string)
	return value, ok && len(value) <= limit && identifierText.MatchString(value)
}

func (f fields) count(name string) (uint64, bool) {
	value, ok := f.number(name)
	if !ok || value < 0 || value > maximumCount || value != math.Trunc(value) {
		return 0, false
	}
	return uint64(value), true
}

// seconds keeps nine decimals, halves upwards: the precision the desktop wire
// has always carried into the observation.
func (f fields) seconds(name string) (float64, bool) {
	value, ok := f.number(name)
	if !ok || value < 0 || value > float64(maximumCount)/1000 {
		return 0, false
	}
	scaled := new(big.Rat).Mul(new(big.Rat).SetFloat64(value), big.NewRat(1_000_000_000, 1))
	scaled.Add(scaled, big.NewRat(1, 2))
	rounded := new(big.Int).Quo(scaled.Num(), scaled.Denom())
	result, _ := new(big.Rat).SetFrac(rounded, big.NewInt(1_000_000_000)).Float64()
	return result, true
}

var timestampText = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})[Tt](\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?(?:[Zz]|\+00:00)$`)

// millis reads a UTC timestamp after the epoch as whole milliseconds.
func millis(value any) (uint64, bool) {
	text, ok := value.(string)
	if !ok || len(text) > 35 {
		return 0, false
	}
	found := timestampText.FindStringSubmatch(text)
	if found == nil {
		return 0, false
	}
	var part [6]int
	for i := range part {
		part[i], _ = strconv.Atoi(found[i+1])
	}
	fraction, _ := strconv.Atoi((found[7] + "000")[:3])
	at := time.Date(part[0], time.Month(part[1]), part[2], part[3], part[4], part[5], fraction*1_000_000, time.UTC)
	// Date normalizes an impossible calendar value, so compare every field.
	if at.UnixMilli() <= 0 || at.Year() != part[0] || int(at.Month()) != part[1] || at.Day() != part[2] ||
		at.Hour() != part[3] || at.Minute() != part[4] || at.Second() != part[5] {
		return 0, false
	}
	return uint64(at.UnixMilli()), true
}

// moment is an optional timestamp: absent is nil, anything unreadable fails.
func (f fields) moment(name string) (*uint64, bool) {
	if f[name] == nil {
		return nil, true
	}
	value, ok := millis(f[name])
	return &value, ok
}

// category is an optional failure category. An unsupported one is not the
// absence of a failure.
func (f fields) category() (*string, bool) {
	if f["failure_category"] == nil {
		return nil, true
	}
	value, ok := f.word("failure_category", "http_error", "timeout", "canceled", "network_error", "request_error")
	return &value, ok
}

func (f fields) httpStatus() (*uint64, bool) {
	if f["http_status"] == nil {
		return nil, true
	}
	value, ok := f.count("http_status")
	if ok && value == 0 {
		return nil, true
	}
	return &value, ok && value >= 100 && value <= 599
}

// parseHealth reads a schema-v1 report. An unreadable report is nil; an
// unreadable component or detail block is left out of the rest.
func parseHealth(data []byte) *connection.Sample {
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var report fields
	if decoder.Decode(&report) != nil {
		return nil
	}
	version, numbered := report.number("schema_version")
	live, hasLive := report.boolean("live")
	ready, hasReady := report.boolean("ready")
	truncated, hasTruncated := report.optional("truncated")
	at, hasAt := millis(report["snapshot_at"])
	runtime := report.object("runtime")
	instance, hasInstance := runtime.identifier("instance_id", 128)
	started, hasStarted := millis(runtime["started_at"])
	lifecycle, hasLifecycle := runtime.word("lifecycle", "starting", "running", "draining")
	limited, hasLimited := runtime.optional("limited")
	if !numbered || version != 1 || !hasLive || !hasReady || !hasTruncated || !hasAt ||
		!hasInstance || !hasStarted || !hasLifecycle || !hasLimited {
		return nil
	}
	components := report.object("components")
	return &connection.Sample{
		SnapshotAtMillis:       at,
		RuntimeInstanceID:      instance,
		RuntimeStartedAtMillis: started,
		RuntimeLifecycle:       lifecycle,
		RuntimeLimited:         limited,
		Live:                   live,
		Ready:                  ready,
		Truncated:              truncated,
		ControlPlane:           controlHealth(components.object("control-plane")),
		ResponseDelivery:       deliveryHealth(components.object("response-delivery")),
	}
}

// component is what every component block states about itself.
func component(input fields) (status string, limited bool, observed *uint64, ok bool) {
	status, hasStatus := input.word("status", "ok", "degraded", "unknown", "disabled")
	limited, hasLimited := input.boolean("limited")
	observed, hasObserved := input.moment("observed_at")
	return status, limited, observed, hasStatus && hasLimited && hasObserved
}

func controlHealth(input fields) *connection.ControlPlane {
	status, limited, observed, ok := component(input)
	state, hasState := input.word("state", "starting", "polling", "idle", "backoff", "backpressured", "stopped")
	if !ok || !hasState {
		return nil
	}
	return &connection.ControlPlane{
		Status:           status,
		State:            state,
		Limited:          limited,
		ObservedAtMillis: observed,
		Details:          controlDetails(input.object("details")),
	}
}

func controlDetails(input fields) *connection.ControlPlaneDetails {
	attempt, a := input.moment("last_attempt")
	success, b := input.moment("last_success")
	failed, c := input.moment("last_error")
	retry, d := input.moment("next_retry")
	failures, e := input.count("consecutive_failures")
	age, f := input.seconds("current_poll_age_seconds")
	configured, g := input.seconds("configured_wait_seconds")
	effective, h := input.seconds("effective_wait_seconds")
	deadline, i := input.seconds("deadline_seconds")
	category, j := input.category()
	status, k := input.httpStatus()
	if !a || !b || !c || !d || !e || !f || !g || !h || !i || !j || !k {
		return nil
	}
	return &connection.ControlPlaneDetails{
		LastAttemptMillis:     attempt,
		LastSuccessMillis:     success,
		LastErrorMillis:       failed,
		NextRetryMillis:       retry,
		ConsecutiveFailures:   failures,
		CurrentPollAgeSeconds: age,
		ConfiguredWaitSeconds: configured,
		EffectiveWaitSeconds:  effective,
		DeadlineSeconds:       deadline,
		FailureCategory:       category,
		HTTPStatus:            status,
	}
}

func deliveryHealth(input fields) *connection.Delivery {
	status, limited, observed, ok := component(input)
	state, hasState := input.identifier("state", 32)
	if !ok || !hasState {
		return nil
	}
	return &connection.Delivery{
		Status:           status,
		State:            state,
		Limited:          limited,
		ObservedAtMillis: observed,
		Details:          deliveryDetails(input.object("details")),
	}
}

func deliveryDetails(input fields) *connection.DeliveryDetails {
	progress, a := input.count("in_progress")
	attempts, b := input.count("attempts")
	retries, c := input.count("retries")
	accepted, d := input.count("accepted")
	completed, e := input.count("completed")
	terminal, f := input.count("terminal_failures")
	lastAccepted, g := input.moment("last_accepted")
	lastCompleted, h := input.moment("last_completed")
	lastFailure, i := input.moment("last_failure")
	disposition, j := input.identifier("disposition", 32)
	category, k := input.category()
	status, l := input.httpStatus()
	if !a || !b || !c || !d || !e || !f || !g || !h || !i || !j || !k || !l {
		return nil
	}
	return &connection.DeliveryDetails{
		InProgress:          progress,
		Attempts:            attempts,
		Retries:             retries,
		Accepted:            accepted,
		Completed:           completed,
		TerminalFailures:    terminal,
		LastAcceptedMillis:  lastAccepted,
		LastCompletedMillis: lastCompleted,
		LastFailureMillis:   lastFailure,
		Disposition:         disposition,
		FailureCategory:     category,
		HTTPStatus:          status,
	}
}
