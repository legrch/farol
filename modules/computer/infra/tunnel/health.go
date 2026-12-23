//go:build unix

package tunnel

import (
	"context"
	"net/http"
	"time"
)

const probeTimeout = time.Second

// probes reaches only the loopback locator of the owned tunnel: no proxy, no
// redirect and no connection that a replacement on the same port could inherit.
var probes = &http.Client{
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// probeReady is one bounded readiness request.
func probeReady(ctx context.Context, url string) bool {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	response, err := probes.Do(request)
	if err != nil {
		return false
	}
	_ = response.Body.Close()
	return response.StatusCode >= 200 && response.StatusCode < 300
}
