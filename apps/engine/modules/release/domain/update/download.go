package update

const (
	maximumPackageBytes  int64 = 2_147_483_648
	publishMilliseconds  int64 = 250
	candidateChangedCode       = "UPDATE_CANDIDATE_CHANGED"
)

// transfer is the accepted progress of the outstanding download.
type transfer struct {
	bytes       int64
	total       int64 // zero until the first report
	verifying   bool
	published   bool
	publishedAt int64
	shown       int64 // the bytes of the newest publication
}

func (t *turn) download(ticket ticket, next follow) {
	if t.closing() || t.lane.busy || !t.initialized || t.retained || t.view.Phase != Available ||
		t.available.serial == 0 || t.view.Version != t.available.version {
		t.done(ticket)
		return
	}
	previous, expected := t.view, t.available
	t.available = candidate{}
	t.begin(downloading, ticket)
	t.lane.follow, t.lane.previous, t.lane.expected = next, previous, expected
	t.present(View{Phase: Downloading}, announced)
}

func (t *turn) downloaded(answer Answer) {
	switch value := answer.(type) {
	case Staged:
		// A staged archive with a mismatched candidate requires reconciliation.
		// Never offer it as Ready or silently download a replacement.
		if value.Package.Version != t.lane.expected.version || value.Package.BuildID != t.lane.expected.buildID {
			t.present(failedView(candidateChangedCode, true), published)
			return
		}
		t.retain(value.Package)
	case Refused:
		t.limited = value.RetryAt
		t.refuseStaging(value)
	default:
		t.thrown()
	}
}

// report publishes a transfer observation.
func (t *turn) report(report Report) Rejection {
	if report.Effect == 0 || t.lane.wait.ID != report.Effect || t.lane.wait.Kind != Transfer {
		return NotOutstanding
	}
	progress := report.Progress
	accepted := &t.lane.transfer
	if t.closing() || t.view.Phase != Downloading || accepted.verifying {
		return Applied
	}
	switch progress.Stage {
	case Transferring:
		if !admissible(progress, accepted.bytes, accepted.total) {
			return Applied
		}
		accepted.bytes, accepted.total = progress.ReceivedBytes, progress.TotalBytes
		// The same counts again say nothing new, the final ones included.
		repeated := accepted.published && accepted.bytes == accepted.shown
		if !t.now.Read || repeated || throttled(t.now.Milliseconds, *accepted) {
			return Applied
		}
		accepted.published, accepted.publishedAt, accepted.shown = true, t.now.Milliseconds, accepted.bytes
	case Verifying:
		accepted.verifying = true
		progress = Progress{Stage: Verifying}
	default:
		return Applied
	}
	t.view = View{Phase: Downloading, Progress: progress}
	t.tell(Effect{Kind: Publish, View: t.View()})
	return Applied
}

// admissible counters are sane, monotonic and agree on one total.
func admissible(progress Progress, bytes, total int64) bool {
	return progress.ReceivedBytes >= 0 && progress.ReceivedBytes <= progress.TotalBytes &&
		progress.TotalBytes > 0 && progress.TotalBytes <= maximumPackageBytes &&
		progress.ReceivedBytes >= bytes && (total == 0 || progress.TotalBytes == total)
}

// throttled rate limits intermediate ticks; the final byte count passes, once.
func throttled(now int64, accepted transfer) bool {
	return accepted.published && now >= accepted.publishedAt && now-accepted.publishedAt < publishMilliseconds &&
		accepted.bytes != accepted.total
}
