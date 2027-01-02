// Package launch connects a granted launch to the handoff reader.
package launch

type Client func()

func New(source func()) Client {
	return Client(source)
}

func (c Client) Launched() {
	c()
}
