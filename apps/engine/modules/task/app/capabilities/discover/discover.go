package discover

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Discover judges every place once. What it finished before the time ran out
// stands; what it did not finish is left out.
func (c *Capability) Discover(ctx context.Context) (codex.Discovery, error) {
	ctx, cancel := c.d.Deadlines.WithTimeout(ctx, budget)
	defer cancel()
	unjudged := map[string]bool{}
	places, searched := c.places(ctx, unjudged)
	if len(places) > maximumPlaces || len(searched) > maximumPlaces {
		return codex.Discovery{}, ErrUnbounded
	}
	// Two names of one file are read and judged once. A file that was not
	// finished is kept as nil and not read again.
	judged := map[string]*codex.Candidate{}
	var found []codex.Candidate
	for _, place := range places {
		if ctx.Err() != nil {
			unjudged[place.Path] = true
			continue
		}
		candidate, present, finished := c.resolve(ctx, place, judged)
		if !finished {
			unjudged[place.Path] = true
		} else if present {
			found = append(found, candidate)
		}
	}
	looked := []string{}
	for _, name := range searched {
		if !unjudged[name] {
			looked = append(looked, name)
		}
	}
	return codex.Discovery{
		Candidates: codex.Choose(found),
		Searched:   looked,
		Incomplete: len(unjudged) > 0,
	}, nil
}

// places are the fixed paths and then the listed ones; searched names each
// listed directory and each path once. A directory that was not listed in time
// is marked unjudged.
func (c *Capability) places(ctx context.Context, unjudged map[string]bool) ([]codex.Place, []string) {
	searched := []string{}
	seen := map[string]bool{}
	note := func(path string) {
		if !seen[path] {
			seen[path] = true
			searched = append(searched, path)
		}
	}
	places := append([]codex.Place(nil), c.d.Places.Fixed...)
	for _, listing := range c.d.Places.Listings {
		note(listing.Directory)
		bounded, end := c.d.Deadlines.WithTimeout(ctx, candidateBudget)
		versions, listed := within(bounded, c, listing.Directory, func(context.Context) []string {
			return c.d.Files.Versions(listing.Directory)
		})
		end()
		if !listed {
			unjudged[listing.Directory] = true
		}
		places = append(places, listing.Expand(versions)...)
	}
	for _, place := range places {
		note(place.Path)
	}
	return places, searched
}
