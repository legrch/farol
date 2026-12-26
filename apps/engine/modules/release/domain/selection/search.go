package selection

import (
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

const (
	maxManifestBytes = 16_384
	// A search passes at most this many releases whose manifest is of a later
	// format than this Farol reads before it stops looking lower.
	maxNewerFormats = 4
	assetHost       = "https://release-assets.githubusercontent.com/"
)

// Read is the one document a search needs next. Limit bounds its bytes while
// they arrive. Redirected says that GitHub may answer from its asset host.
type Read struct {
	URL        string
	Limit      int64
	Redirected bool
}

// Answer is what became of a Read: the bytes and where they came from, or the
// refusal the request ended with. Reason is the diagnostic word beside it, and
// nothing is decided from it. RetryAt is when GitHub's limit ends, in
// milliseconds, zero without one.
type Answer struct {
	Body      []byte
	FinalURL  string
	Redirects []string
	Refusal   Refusal
	Reason    string
	RetryAt   int64
}

// Candidate is the release that updates the installed one.
type Candidate struct {
	Manifest      Manifest `json:"manifest"`
	ManifestAsset Asset    `json:"manifestAsset"`
	ArchiveAsset  Asset    `json:"archiveAsset"`
	Tag           string   `json:"tag"`
	Notes         string   `json:"notes,omitempty"`
}

// Result is the end of a search. Without a refusal, a search for an update that
// has no Candidate found none; a search for the installed release has Own.
// Reason is the word that a request which ended the search gave.
type Result struct {
	Refusal   Refusal
	Reason    string
	RetryAt   int64
	Candidate *Candidate
	Own       *Manifest
}

// Search asks for one document after another until it has a result. It does no
// request itself.
type Search struct {
	installed Installed
	channel   Channel
	own       bool
	pin       signature.Pin
	list      catalogue
	// chosen are the releases left to look at, latest first; asset is the
	// manifest of the first, once the list is known.
	chosen []Release
	asset  Asset
	passed int
	result *Result
}

// Newer searches for the latest release that follows the installed one, of the
// publisher that the installed one trusts.
func Newer(installed Installed, channel Channel, pin signature.Pin) *Search {
	return begin(&Search{installed: installed, channel: channel, pin: pin})
}

// Own searches for the published manifest of the installed release itself. It
// states what was published and proves nothing about the installed bytes: the
// caller must still measure them against it.
func Own(installed Installed, channel Channel, pin signature.Pin) *Search {
	return begin(&Search{installed: installed, channel: channel, own: true, pin: pin})
}

func begin(s *Search) *Search {
	if !s.installed.valid() || s.channel != Stable && s.channel != OwnerBeta {
		s.refuse(InstalledInvalid)
	}
	return s
}

func (s *Search) refuse(refusal Refusal) { s.result = &Result{Refusal: refusal} }

// Result is the end of the search, once there is one.
func (s *Search) Result() (Result, bool) {
	if s.result == nil {
		return Result{}, false
	}
	return *s.result, true
}

// Next is the document to read; there is none after the end.
func (s *Search) Next() (Read, bool) {
	switch {
	case s.result != nil:
		return Read{}, false
	case !s.list.complete():
		return Read{URL: s.list.next(), Limit: maxPageBytes}, true
	}
	return Read{URL: s.asset.URL, Limit: maxManifestBytes, Redirected: true}, true
}

// Take gives the answer to the document Next names.
func (s *Search) Take(answer Answer) {
	read, open := s.Next()
	if !open {
		return
	}
	if answer.Refusal != "" {
		s.result = &Result{Refusal: ended(answer.Refusal), Reason: answer.Reason, RetryAt: answer.RetryAt}
		return
	}
	value, ok := document.Decode(answer.Body)
	switch {
	case !ok:
		s.refuse(NetworkFailure)
	case !provenance(read, answer):
		s.refuse(WrongProvenance)
	case read.Redirected:
		s.admit(value)
	default:
		if refusal := s.list.take(value); refusal != "" {
			s.refuse(refusal)
		} else if s.list.complete() {
			s.choose()
		}
	}
}

// ended is the refusal a request can end with; any other is a lost request.
func ended(refusal Refusal) Refusal {
	switch refusal {
	case NetworkFailure, Interrupted, Oversize, PackageMismatch, RateLimited, ReleaseWithdrawn, DiskFull, DownloadTimedOut, StageUnavailable:
		return refusal
	}
	return NetworkFailure
}

// provenance is whether the answer came from the asked address or, for an asset,
// by the one redirect to GitHub's asset host.
func provenance(read Read, answer Answer) bool {
	if len(answer.Redirects) == 0 {
		return answer.FinalURL == read.URL
	}
	_, fragment, _ := strings.Cut(answer.FinalURL, "#")
	return read.Redirected && slices.Equal(answer.Redirects, []string{read.URL, answer.FinalURL}) &&
		strings.HasPrefix(answer.FinalURL, assetHost) && fragment == ""
}

// choose takes from the whole list the releases to look at. One malformed entry
// refuses the list, whatever the others are.
func (s *Search) choose() {
	for _, value := range s.list.entries() {
		release, found, refusal := readRelease(value)
		if refusal != "" {
			s.refuse(refusal)
			return
		}
		if !found || !s.channel.Holds(release.Version) {
			continue
		}
		order, _ := Compare(release.Version, s.installed.Version)
		if s.own != (order == 0) || order < 0 {
			continue
		}
		if s.own && len(s.chosen) > 0 {
			s.refuse(ReleaseInvalid)
			return
		}
		s.chosen = append(s.chosen, release)
	}
	latest := func(left, right Release) int {
		order, _ := Compare(right.Version, left.Version)
		return order
	}
	slices.SortStableFunc(s.chosen, latest)
	// Two releases of one version are ambiguous: the order of the list must not
	// pick one.
	for index := 1; index < len(s.chosen); index++ {
		if latest(s.chosen[index-1], s.chosen[index]) == 0 {
			s.refuse(ReleaseInvalid)
			return
		}
	}
	s.open()
}

// open turns to the manifest of the first release left.
func (s *Search) open() {
	switch {
	case len(s.chosen) == 0 && s.own:
		s.refuse(ReleaseNotFound)
		return
	case len(s.chosen) == 0 && s.passed == 0:
		s.result = &Result{}
		return
	case len(s.chosen) == 0 || s.passed == maxNewerFormats:
		s.refuse(FormatNewer)
		return
	}
	asset, found := s.chosen[0].asset(manifestName)
	switch {
	case !found:
		s.refuse(AssetMissing)
	case asset.Size > maxManifestBytes:
		s.refuse(Oversize)
	}
	s.asset = asset
}

// admit takes the manifest of the first release left. A release in a later
// format is passed, so that an older bridge release stays reachable; any other
// refusal ends the search.
func (s *Search) admit(value any) {
	manifest, refusal := published(value, s.pin)
	release := s.chosen[0]
	switch {
	case refusal == FormatNewer && !s.own:
		s.passed++
		s.chosen = s.chosen[1:]
		s.open()
		return
	case refusal != "":
		s.refuse(refusal)
		return
	case manifest.Version != release.Version || manifest.Channel != s.channel:
		s.refuse(ReleaseMismatch)
		return
	case s.own && manifest.BuildVersion != s.installed.BuildVersion:
		s.refuse(ReleaseMismatch)
		return
	case s.own:
		s.result = &Result{Own: &manifest}
		return
	case !s.installed.Precedes(manifest):
		s.refuse(ReleaseMismatch)
		return
	}
	archive, found := release.asset(manifest.ArchiveName)
	switch {
	case !found:
		s.refuse(AssetMissing)
	case archive.Size != manifest.ArchiveSize:
		s.refuse(ReleaseMismatch)
	default:
		s.result = &Result{Candidate: &Candidate{Manifest: manifest, ManifestAsset: s.asset, ArchiveAsset: archive, Tag: release.Tag, Notes: release.Notes}}
	}
}
