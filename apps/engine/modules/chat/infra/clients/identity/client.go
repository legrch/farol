// Package identity adapts the identifier source selected for each Chat owner.
package identity

type Client func() (string, error)

func New(source func() (string, error)) Client {
	return Client(source)
}

func (c Client) NewID() (string, error) {
	return c()
}
