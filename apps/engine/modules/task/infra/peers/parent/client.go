package parent

import wire "github.com/legrch/farol/gen/desktop/v1"

// Client keeps the original identity so each grant can check the live registry.
type Client struct {
	context wire.Context
	owner   string
	chat    Backend
	shape   func(string, any) error
	id      func(string) bool
}

func New(peer wire.Context, owner string, chat Backend, shape func(string, any) error, id func(string) bool) Client {
	return Client{
		context: peer,
		owner:   owner,
		chat:    chat,
		shape:   shape,
		id:      id,
	}
}

func (p Client) Bound() bool {
	return Bound(p.context, p.owner, p.chat, p.shape, p.id)
}
