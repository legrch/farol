package mutation

import (
	"cmp"
	"errors"
	"slices"
	"time"
)

// errRetentionStore means the listing is not a closed set of records, so no
// plan may be written: an undecodable record, a name that is not a record (a
// leftover writer stage, an orphan output chunk), a link to a missing record or
// a repeated key. Those refuse in every build today and stay untouched.
var errRetentionStore = errors.New("retention: the listing is not a closed set of records")

// retentionMember is one name of the store as stat and decode saw it. links
// are the keys it is bound to (a terminal and its output chunks, a scratch
// parent and its cleanup children and file mutation, a self-test parent and
// its marker). protected is set by the caller for every record kind that
// outlives settled history: a v4 process intent, a write terminal whose
// process group is unconfirmed, and any prepared or outcome_unknown record.
type retentionMember struct {
	key       string
	size      int64
	mtime     time.Time
	protected bool
	foreign   bool
	links     []string
}

// retentionGroup is one connected set of members. A group is deleted whole or
// not at all; that is what keeps every build's qualifier satisfied.
type retentionGroup struct {
	keys []string
	size int64
	// age is trusted now minus the newest clamped mtime among the members.
	age time.Duration
	// expire marks a protected group past its 30 days: its bytes go to the
	// audit log before it is deleted.
	expire bool
}

// retentionPlan is the decision for one pass. It carries no side effect.
type retentionPlan struct {
	gate retentionGate
	// pass says the trigger is met; groups is empty when it is not.
	pass bool
	// groups is at most one batch, oldest first, ties by first key.
	groups []retentionGroup
	// prunable counts every group the policy would delete, not just the batch.
	prunable      int
	prunableBytes int64
	// names and bytes describe the store as listed.
	names int
	bytes int64
	// unknown reports that the store still exceeds the old walls after the
	// groups this plan selects are gone (none when no pass starts). The walls
	// are a guard: they never delete anything the ages keep, so the start
	// reports unknown and continues.
	unknown bool
}

// planRetention decides which groups a pass prunes or expires. A settled group
// is prunable when its age exceeds the settled floor; a group with any
// protected member only when its age reaches the unknown expiry. A closed
// clock gate makes nothing prunable. A pass starts when 256 groups or 4 MiB are
// prunable, or any prunable group is older than 14 days.
func planRetention(policy retentionPolicy, trust retentionTrust, members []retentionMember) (retentionPlan, error) {
	policy = policy.bounded()
	index := make(map[string]int, len(members))
	for n, m := range members {
		if _, repeated := index[m.key]; repeated || m.key == "" || m.size < 0 || m.foreign {
			return retentionPlan{}, errRetentionStore
		}
		index[m.key] = n
	}
	root := make([]int, len(members))
	for n := range root {
		root[n] = n
	}
	find := func(n int) int {
		for root[n] != n {
			root[n] = root[root[n]]
			n = root[n]
		}
		return n
	}
	for n, m := range members {
		for _, link := range m.links {
			other, ok := index[link]
			if !ok {
				return retentionPlan{}, errRetentionStore
			}
			if a, b := find(n), find(other); a != b {
				root[max(a, b)] = min(a, b)
			}
		}
	}
	byRoot := map[int]*retentionGroup{}
	protected := map[int]bool{}
	plan := retentionPlan{gate: trust.gate, names: len(members)}
	var order []int
	for n, m := range members {
		r := find(n)
		g := byRoot[r]
		if g == nil {
			g = &retentionGroup{age: -1}
			byRoot[r] = g
			order = append(order, r)
		}
		g.keys = append(g.keys, m.key)
		g.size += m.size
		if age := trust.age(m.mtime); g.age < 0 || age < g.age {
			g.age = age
		}
		protected[r] = protected[r] || m.protected
		plan.bytes += m.size
	}
	var prunable []retentionGroup
	overdue := false
	for _, r := range order {
		g := byRoot[r]
		slices.Sort(g.keys)
		g.expire = protected[r] && g.age >= policy.unknown
		if trust.gate != retentionOpen || !(g.expire || !protected[r] && g.age > policy.settled) {
			continue
		}
		prunable = append(prunable, *g)
		plan.prunableBytes += g.size
		plan.prunable++
		overdue = overdue || g.age > policy.overdue
	}
	plan.pass = plan.prunable >= policy.groups || plan.prunableBytes >= policy.bytes || overdue
	if plan.pass {
		slices.SortFunc(prunable, func(a, b retentionGroup) int {
			return cmp.Or(cmp.Compare(b.age, a.age), slices.Compare(a.keys, b.keys))
		})
		plan.groups = prunable[:min(len(prunable), policy.batch)]
	}
	retainedNames, retainedBytes := len(members), plan.bytes
	for _, g := range plan.groups {
		retainedNames -= len(g.keys)
		retainedBytes -= g.size
	}
	plan.unknown = retainedNames > retentionWallNames || retainedBytes > retentionWallBytes
	return plan, nil
}
