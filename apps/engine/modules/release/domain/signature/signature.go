// Package signature says whose packages this build trusts.
package signature

import "regexp"

// BundleID is the bundle that every publisher signs.
const BundleID = "io.github.legrch.farol"

// team is SIGNING_TEAM_ID of tooling/signing-policy.mjs. While it is empty this
// build is unsigned, and trusts no signed package.
const team = ""

var teamForm = regexp.MustCompile(`^[A-Z0-9]{10}$`)

// Pin is the one team whose packages are trusted. The zero pin trusts none.
type Pin struct{ team string }

// Pinned is the team compiled into this build.
func Pinned() Pin { return Of(team) }

// Of pins a team.
func Of(team string) Pin { return Pin{team: team} }

// Set reports whether this build has a publisher, and so is a signed one.
func (p Pin) Set() bool { return p.team != "" }

// Trusts reports whether team is the pinned one. A pin that is no team trusts
// nobody.
func (p Pin) Trusts(team string) bool { return teamForm.MatchString(team) && team == p.team }

// Takes reports whether a package of that team may come next; an unsigned one has
// none. A signed build takes only packages of its own team, an unsigned build only
// unsigned ones.
func (p Pin) Takes(team string) bool { return team == "" && !p.Set() || p.Trusts(team) }
