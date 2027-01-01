// Package sparkle adapts the app's optional, dynamically loaded update framework.
package sparkle

import "github.com/legrch/farol/apps/engine/modules/release/domain/update"

type client struct {
	place     update.Place
	installed update.Release
}

func (c *client) Place() update.Place       { return c.place }
func (c *client) Installed() update.Release { return c.installed }
