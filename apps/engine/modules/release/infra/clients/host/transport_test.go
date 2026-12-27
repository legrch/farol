package host

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	service "github.com/legrch/farol/apps/engine/modules/release/app/services/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
)

const (
	page       = "https://api.github.com/repos/legrch/farol/releases?per_page=100"
	files      = "github.com/legrch/farol/releases/download/v0.1.1"
	manifest   = "https://" + files + "/farol-release.json"
	archiveURL = "https://" + files + "/archive.zip"
	caseTable  = "../../../../../../../tests/fixtures/release-transport-cases.json"
)

// github is a local TLS server that stands for every host of a release. Its
// certificate is made here and trusted only through trusting.
type github struct {
	address string
	pem     []byte
	mu      sync.Mutex
	asked   []string
	sent    []map[string]string
	// reply writes the whole answer to one request; the connection then closes.
	reply func(net.Conn)
}

func serve(t *testing.T, reply func(net.Conn)) *github {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "update fixture"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{"api.github.com", "github.com", "release-assets.githubusercontent.com"},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		t.Fatal(err)
	}
	server := &github{address: listener.Addr().String(), pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), reply: reply}
	var running sync.WaitGroup
	running.Go(func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			running.Go(func() { server.answer(connection) })
		}
	})
	t.Cleanup(func() { _ = listener.Close(); running.Wait() })
	return server
}

func (g *github) answer(connection net.Conn) {
	defer connection.Close()
	request, err := http.ReadRequest(bufio.NewReader(connection))
	if err != nil {
		return
	}
	sent := map[string]string{}
	for name, values := range request.Header {
		sent[strings.ToLower(name)] = strings.Join(values, ", ")
	}
	if request.Close {
		sent["connection"] = "close"
	}
	g.mu.Lock()
	g.asked = append(g.asked, "https://"+request.Host+request.RequestURI)
	g.sent = append(g.sent, sent)
	reply := g.reply
	g.mu.Unlock()
	reply(connection)
}

func (g *github) requests() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.asked)
}

// trusting is the product's client with the two things a test may change: where
// names lead, and that this one certificate is trusted.
func trusting(address string, certificate []byte) *Client {
	c := New()
	c.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	if certificate != nil {
		c.http.TLSClientConfig.RootCAs = x509.NewCertPool()
		c.http.TLSClientConfig.RootCAs.AppendCertsFromPEM(certificate)
	}
	return c
}

func (g *github) client() *Client { return trusting(g.address, g.pem) }

func write(connection net.Conn, parts ...string) {
	for _, part := range parts {
		_, _ = io.WriteString(connection, part)
	}
}

func privateRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

func archiveOf(text string) download.Archive {
	sum := sha256.Sum256([]byte(text))
	return download.Archive{Size: int64(len(text)), SHA256: hex.EncodeToString(sum[:])}
}

// left is what the archive folder of root holds: at most one private file.
func left(t *testing.T, root string) (state, text string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "github-updates"))
	if errors.Is(err, os.ErrNotExist) {
		return "none", ""
	}
	if err != nil || len(entries) != 1 {
		t.Fatalf("folder holds %v, %v", entries, err)
	}
	if info, err := entries[0].Info(); err != nil || info.Mode() != 0o600 {
		t.Fatalf("file is %v, %v", info, err)
	}
	data, err := os.ReadFile(filepath.Join(root, "github-updates", entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		return "empty", ""
	}
	return "whole", string(data)
}

type cases struct {
	Schema  string            `json:"schema"`
	About   []string          `json:"about"`
	Now     int64             `json:"now"`
	Headers map[string]string `json:"headers"`
	Cases   []struct {
		Name    string `json:"name"`
		URL     string `json:"url"`
		Limit   int64  `json:"limit"`
		Replies []struct {
			Status  int         `json:"status"`
			Headers [][2]string `json:"headers"`
			Chunks  []string    `json:"chunks"`
		} `json:"replies"`
		Asked []string `json:"asked"`
		End   struct {
			Refusal   selection.Refusal `json:"refusal"`
			Reason    download.Reason   `json:"reason"`
			RetryAt   int64             `json:"retryAt"`
			FinalURL  string            `json:"finalUrl"`
			Redirects []string          `json:"redirects"`
			Text      string            `json:"text"`
		} `json:"end"`
		Left string `json:"left"`
	} `json:"cases"`
}

// The replay of the table shared with the TypeScript transport, through the
// real client, service and stage.
func TestSharedCases(t *testing.T) {
	raw, err := os.ReadFile(caseTable)
	if err != nil {
		t.Fatal(err)
	}
	filled := strings.NewReplacer("<page>", page, "<manifest>", manifest, "<archive>", archiveURL,
		"<insecure>", strings.Replace(archiveURL, "https:", "http:", 1), "<product>", "Farol").Replace(string(raw))
	decoder := json.NewDecoder(strings.NewReader(filled))
	decoder.DisallowUnknownFields()
	var table cases
	if err := decoder.Decode(&table); err != nil || table.Schema != "farol.release-transport-cases/1" || len(table.Cases) == 0 {
		t.Fatalf("table = %v with %d cases", err, len(table.Cases))
	}
	for _, row := range table.Cases {
		t.Run(row.Name, func(t *testing.T) {
			var next int
			var mu sync.Mutex
			server := serve(t, func(connection net.Conn) {
				mu.Lock()
				defer mu.Unlock()
				if next == len(row.Replies) {
					return
				}
				reply := row.Replies[next]
				next++
				if reply.Status == 0 {
					return
				}
				write(connection, "HTTP/1.1 "+strconv.Itoa(reply.Status)+" Fixture\r\n")
				for _, header := range reply.Headers {
					write(connection, header[0]+": "+header[1]+"\r\n")
				}
				write(connection, "connection: close\r\n\r\n")
				write(connection, reply.Chunks...)
			})
			c := server.client()
			c.now = func() time.Time { return time.UnixMilli(table.Now) }
			if row.Left == "" {
				got := c.Read(t.Context(), selection.Read{URL: row.URL, Limit: row.Limit, Redirected: selection.SourceOf(row.URL) == selection.SourceAsset})
				if got.Refusal != row.End.Refusal || got.Reason != string(row.End.Reason) || got.RetryAt != row.End.RetryAt || got.FinalURL != row.End.FinalURL ||
					!slices.Equal(got.Redirects, row.End.Redirects) || string(got.Body) != row.End.Text {
					t.Errorf("answer = %+v (%s), want %+v", got, got.Body, row.End)
				}
			} else {
				root := privateRoot(t)
				whole := ""
				if len(row.Replies) > 0 {
					whole = strings.Join(row.Replies[len(row.Replies)-1].Chunks, "")
				}
				archive := download.Archive{Size: row.Limit, SHA256: archiveOf(whole).SHA256}
				result, err := service.New(c, stage.New()).Download(t.Context(), service.DownloadCommand{Root: root, URL: row.URL, Archive: archive})
				var failure *download.Failure
				if errors.As(err, &failure) {
					if failure.Refusal != row.End.Refusal || failure.Reason != row.End.Reason || failure.RetryAt != row.End.RetryAt || failure.Unknown {
						t.Errorf("failure = %+v, want %+v", failure, row.End)
					}
				} else if err != nil || row.End.Refusal != "" || filepath.Dir(result.Handle) != filepath.Join(root, "github-updates") {
					t.Errorf("result = %+v %v, want %+v", result, err, row.End)
				}
				state, text := left(t, root)
				if state != row.Left || state == "whole" && text != whole {
					t.Errorf("left %s %q, want %s", state, text, row.Left)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if got := server.requests(); !slices.Equal(got, row.Asked) || next != len(row.Replies) {
				t.Errorf("asked %v and used %d replies, want %v", got, next, row.Asked)
			}
			for _, sent := range server.sent {
				if !maps.Equal(sent, table.Headers) {
					t.Errorf("sent %v, want %v", sent, table.Headers)
				}
			}
		})
	}
}

func TestOnlyTheSystemIsTrusted(t *testing.T) {
	server := serve(t, func(connection net.Conn) { write(connection, "HTTP/1.1 200 OK\r\n\r\n[]") })
	read := selection.Read{URL: page, Limit: 100}
	if got := trusting(server.address, nil).Read(t.Context(), read); got.Refusal != selection.NetworkFailure {
		t.Errorf("a stranger's certificate gave %+v", got)
	}
	certificate := filepath.Join(t.TempDir(), "certificate.pem")
	if err := os.WriteFile(certificate, server.pem, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range trustVariables {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, certificate)
			if _, failure := server.client().open(t.Context(), page, 100, time.Minute); failure == nil || failure.Refusal != selection.NetworkFailure || failure.Reason != download.ReasonTrust {
				t.Errorf("trust from the environment gave %v", failure)
			}
			if got := server.client().Read(t.Context(), read); got.Refusal != selection.NetworkFailure || got.Reason != string(download.ReasonTrust) {
				t.Errorf("the document request gave %+v", got)
			}
		})
	}
	if asked := server.requests(); len(asked) != 0 {
		t.Errorf("asked %v", asked)
	}
}

func TestTheProductsClientIsFixed(t *testing.T) {
	c := New()
	config := c.http.TLSClientConfig
	if c.http.Proxy != nil || config.RootCAs != nil || config.InsecureSkipVerify || config.MinVersion != tls.VersionTLS12 ||
		!c.http.DisableKeepAlives || !c.http.DisableCompression || c.http.Protocols.HTTP2() ||
		c.documentTime != 30*time.Second || c.archiveTime != 15*time.Minute {
		t.Fatalf("client = %+v", c)
	}
	// A proxy named by the environment is not asked: the server is reached.
	server := serve(t, func(connection net.Conn) { write(connection, "HTTP/1.1 200 OK\r\n\r\n[]") })
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	if got := server.client().Read(t.Context(), selection.Read{URL: page, Limit: 100}); got.Refusal != "" {
		t.Fatalf("answer = %+v", got)
	}
}

func TestOffline(t *testing.T) {
	var offline Offline
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, ctx := range []context.Context{t.Context(), ctx} {
		for _, url := range []string{page, archiveURL, "", "invalid"} {
			answer := offline.Read(ctx, selection.Read{URL: url, Limit: 100})
			want := refused(download.Refuse(selection.NetworkFailure, download.ReasonNetwork))
			if answer.Refusal != want.Refusal || answer.Reason != want.Reason || answer.RetryAt != 0 ||
				answer.Body != nil || answer.FinalURL != "" || len(answer.Redirects) != 0 {
				t.Errorf("Read(%q) = %+v, want %+v", url, answer, want)
			}
			body, err := offline.Open(ctx, url, 100)
			var failure *download.Failure
			if body != nil || !errors.As(err, &failure) || failure.Refusal != selection.NetworkFailure ||
				failure.Reason != download.ReasonNetwork || failure.RetryAt != 0 || failure.Unknown {
				t.Errorf("Open(%q) = %v, %v", url, body, err)
			}
		}
	}
}
