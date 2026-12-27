// Package host asks GitHub for a page of the release list, a release
// manifest or an archive. One call makes one request, and a second one only
// where GitHub sends a release's file to its asset host. Nothing is ever
// repeated: there is no retry, no kept connection that could cause one, no
// proxy, no cookie and no credential.
package host

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

const (
	// Each request has its own whole time, its connection and body included.
	documentTime = 30 * time.Second
	archiveTime  = 15 * time.Minute

	maxHeaderBytes = 16 * 1024
	agent          = "Farol-Update/1"
)

// Offline refuses update requests without creating a host or performing I/O.
type Offline struct{}

var _ client.ReleaseReader = Offline{}
var _ client.ArchiveSource = Offline{}

func (Offline) Read(context.Context, selection.Read) selection.Answer {
	return refused(download.Refuse(selection.NetworkFailure, download.ReasonNetwork))
}

func (Offline) Open(context.Context, string, int64) (client.ArchiveBody, error) {
	return nil, download.Refuse(selection.NetworkFailure, download.ReasonNetwork)
}

// trustVariables replace the system's trust in certificates inside crypto/x509,
// since Go 1.27 on macOS too. Trust in an update is not the environment's to
// give, so no request is made while one of them is set.
var trustVariables = []string{"SSL_CERT_FILE", "SSL_CERT_DIR"}

// Client is the HTTPS client of updates. New gives the only one a product can
// have; its fields exist for the tests of this package.
type Client struct {
	http                      *http.Transport
	send                      func(*http.Request) (*http.Response, error)
	dial                      func(ctx context.Context, network, address string) (net.Conn, error)
	documentTime, archiveTime time.Duration
	now                       func() time.Time
}

// New trusts what the system trusts and takes nothing else to decide by.
func New() *Client {
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	c := &Client{
		http: &http.Transport{
			Proxy:                  nil,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			DisableKeepAlives:      true,
			DisableCompression:     true,
			MaxResponseHeaderBytes: maxHeaderBytes,
			Protocols:              &protocols,
		},
		dial:         (&net.Dialer{}).DialContext,
		documentTime: documentTime,
		archiveTime:  archiveTime,
		now:          time.Now,
	}
	c.http.DialContext = c.connect
	c.send = sender(c.http)
	return c
}

// requestKey names the context of the request that a connection is made for.
type requestKey struct{}

// connect ends a connection with its one request. The transport lets a dial and
// its TLS handshake outlive the request, for a next one to use; there is none,
// and a peer that never completes a handshake would hold it for ever.
func (c *Client) connect(ctx context.Context, network, address string) (net.Conn, error) {
	if request, ok := ctx.Value(requestKey{}).(context.Context); ok {
		ctx = request
	}
	connection, err := c.dial(ctx, network, address)
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { _ = connection.Close() })
	return connection, nil
}

func trusted() bool {
	return !slices.ContainsFunc(trustVariables, func(name string) bool { return os.Getenv(name) != "" })
}

// answer is a response of status 200 whose head is admitted. cancel ends its
// time and must be called.
type answer struct {
	*http.Response
	final     string
	redirects []string
	cancel    context.CancelFunc
}

func (a *answer) close() error {
	a.cancel()
	return a.Body.Close()
}

// open makes the request, and the one after a redirect.
func (c *Client) open(ctx context.Context, url string, limit int64, whole time.Duration) (*answer, *download.Failure) {
	from := selection.SourceOf(url)
	if from == selection.SourceNone {
		return nil, download.Refuse(selection.NetworkFailure, download.ReasonAddress)
	}
	if !trusted() {
		return nil, download.Refuse(selection.NetworkFailure, download.ReasonTrust)
	}
	got, failure := c.ask(ctx, url, whole)
	if failure != nil {
		return nil, failure
	}
	head := headOf(got.Response)
	hosted := false
	if location := head.Header["location"]; head.Redirected() && from == selection.SourceAsset && selection.Hosted(location) {
		_ = got.close()
		if got, failure = c.ask(ctx, location, whole); failure != nil {
			return nil, failure
		}
		got.redirects = []string{url, location}
		head, hosted = headOf(got.Response), true
	}
	if head.Status != http.StatusOK {
		failure = head.Refused(from, hosted, c.now().UnixMilli())
	} else {
		failure = head.Framed(limit)
	}
	if failure != nil {
		_ = got.close()
		return nil, failure
	}
	return got, nil
}

// ask is one request. The round trip follows no redirect and adds nothing of
// its own but the host and the end of the connection.
func (c *Client) ask(ctx context.Context, url string, whole time.Duration) (*answer, *download.Failure) {
	if ctx.Err() != nil {
		return nil, download.Refuse(selection.Interrupted, download.ReasonCancelled)
	}
	bounded, cancel := context.WithTimeout(ctx, whole)
	request, err := http.NewRequestWithContext(context.WithValue(bounded, requestKey{}, bounded), http.MethodGet, url, nil)
	if err != nil {
		cancel()
		return nil, download.Refuse(selection.NetworkFailure, download.ReasonAddress)
	}
	request.Header = http.Header{
		"User-Agent":      {agent},
		"Accept":          {"application/vnd.github+json"},
		"Accept-Encoding": {"identity"},
	}
	response, err := c.send(request)
	if err != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, download.Refuse(selection.Interrupted, download.ReasonCancelled)
		}
		return nil, download.Refuse(selection.NetworkFailure, download.ReasonNetwork)
	}
	return &answer{Response: response, final: url, cancel: cancel}, nil
}

// headOf keeps the first of a header that may be sent once, and joins the rest.
func headOf(response *http.Response) download.Response {
	header := make(map[string]string, len(response.Header))
	for name, values := range response.Header {
		switch name = strings.ToLower(name); name {
		case "content-length", "location", "retry-after":
			header[name] = values[0]
		default:
			header[name] = strings.Join(values, ", ")
		}
	}
	return download.Response{Status: response.StatusCode, Header: header}
}

// lost is a body that stopped after received bytes.
func lost(ctx context.Context, received int64) *download.Failure {
	switch {
	case ctx.Err() != nil:
		return download.Refuse(selection.Interrupted, download.ReasonCancelled)
	case received > 0:
		return download.Refuse(selection.Interrupted, download.ReasonStream)
	}
	return download.Refuse(selection.NetworkFailure, download.ReasonStream)
}
