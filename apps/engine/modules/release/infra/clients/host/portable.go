//go:build !(linux && farol_linux_desk)

package host

import "net/http"

// sender sends every request of a product over the network.
func sender(transport *http.Transport) func(*http.Request) (*http.Response, error) {
	return transport.RoundTrip
}
