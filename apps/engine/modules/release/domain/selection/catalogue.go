package selection

import (
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
)

const (
	// GitHub answers at most this many releases on a page, so only a shorter
	// page ends the catalogue.
	pageSize = 100
	// The catalogue is bounded: no page past this one is ever asked for.
	maxPages     = 10
	maxPageBytes = 4_194_304
)

// catalogue gathers the whole release list. Pages are separate requests: a
// release published or removed between two of them shifts every later one, so an
// entry can be read twice or not at all. The list counts only when no id repeats
// and every full page reads the same again; the next check can clear a refusal.
// One page needs no such proof.
type catalogue struct {
	pages [][]any
	ended bool
	// confirmed counts the full pages read again.
	confirmed int
}

func pageURL(index int) string {
	url := "https://api.github.com/repos/" + repository + "/releases?per_page=" + strconv.Itoa(pageSize)
	if index == 0 {
		return url
	}
	return url + "&page=" + strconv.Itoa(index+1)
}

// next is the page to read now.
func (c *catalogue) next() string {
	if c.ended {
		return pageURL(c.confirmed)
	}
	return pageURL(len(c.pages))
}

// complete is whether the list is whole and stood still while it was read.
func (c *catalogue) complete() bool {
	return c.ended && c.confirmed == len(c.pages)-1
}

func (c *catalogue) take(value any) Refusal {
	page, ok := value.([]any)
	if !ok || len(page) > pageSize {
		return ReleaseInvalid
	}
	if c.ended {
		again, ok := releaseIDs(page)
		if before, _ := releaseIDs(c.pages[c.confirmed]); !ok || !slices.Equal(again, before) {
			return CatalogueIncomplete
		}
		c.confirmed++
		return ""
	}
	c.pages = append(c.pages, page)
	if len(page) == pageSize {
		// A full last page does not show that the list ends there. Never choose a
		// partial maximum from a cut list.
		if len(c.pages) == maxPages {
			return CatalogueIncomplete
		}
		return ""
	}
	c.ended = true
	if len(c.pages) == 1 {
		return ""
	}
	ids, ok := releaseIDs(c.entries())
	if !ok {
		return ReleaseInvalid
	}
	slices.Sort(ids)
	if len(slices.Compact(ids)) != len(c.entries()) {
		return CatalogueIncomplete
	}
	return ""
}

func (c *catalogue) entries() []any { return slices.Concat(c.pages...) }

func releaseIDs(page []any) ([]int64, bool) {
	ids := make([]int64, 0, len(page))
	for _, value := range page {
		object, _ := value.(map[string]any)
		id, ok := document.Whole(object["id"])
		if !ok || id < 1 {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}
