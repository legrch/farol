//go:build darwin || linux

package socket

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"github.com/legrch/farol/pkg/envelope"
)

// Listen creates a fresh private socket for the exact existing backend and owner.
// A startup failure preserves any partially created path, with no replacement
// listener, stale-path unlink, fallback port or retry.
func Listen(ctx context.Context, endpoint Endpoint, published Published, methods map[string]envelope.Method, sessions Sessions) (*Listener, error) {
	listener, _, err := listen(ctx, endpoint, published, methods, sessions)
	return listener, err
}

type listenStage uint8

const (
	listenReady listenStage = iota
	listenContext
	listenEntropy
	listenConfigPreflight
	listenRootCreate
	listenRootQualify
	listenEndpointConfig
	listenSocketListen
	listenSocketQualify
	listenSocketPermission
	listenSocketPathTooLong
	listenSocketAddressInUse
)

// Retain only fixed diagnostic categories. Never expose the host error or
// socket pathname, and never turn a failed listen into a retry authorization.
func socketFailure(err error) listenStage {
	switch {
	case errors.Is(err, syscall.EPERM), errors.Is(err, syscall.EACCES):
		return listenSocketPermission
	case errors.Is(err, syscall.ENAMETOOLONG):
		return listenSocketPathTooLong
	case errors.Is(err, syscall.EADDRINUSE):
		return listenSocketAddressInUse
	default:
		return listenSocketListen
	}
}

// listen preserves the public error while identifying the failing stage
// for package-local diagnostics. A stage never proves endpoint creation or cleanup.
func listen(ctx context.Context, endpoint Endpoint, published Published, methods map[string]envelope.Method, sessions Sessions) (*Listener, listenStage, error) {
	refused := endpoint.refusal()
	if ctx == nil || ctx.Err() != nil {
		return nil, listenContext, refused
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, listenEntropy, refused
	}
	selected := make(map[string]envelope.Method, len(methods))
	for name, method := range methods {
		selected[name] = method
	}
	config := listenerConfig{
		endpoint:  endpoint,
		path:      socketParent + "/pending.sock",
		token:     hex.EncodeToString(secret[:]),
		published: maps.Clone(published),
		methods:   selected,
		sessions:  sessions,
	}
	if validateListener(config) != nil {
		return nil, listenConfigPreflight, refused
	}
	if !qualifiedSocketParent() {
		return nil, listenRootQualify, refused
	}
	root, err := os.MkdirTemp(socketParent, endpoint.Root)
	if err != nil {
		return nil, listenRootCreate, refused
	}
	info, err := os.Lstat(root)
	if err != nil || !safeRoot(root, info) {
		return nil, listenRootQualify, refused
	}
	config.path = filepath.Join(root, endpoint.Socket)
	if validateListener(config) != nil {
		return nil, listenEndpointConfig, refused
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{
		Name: config.path,
		Net:  "unix",
	})
	if err != nil {
		return nil, socketFailure(err), refused
	}
	listener.SetUnlinkOnClose(false)
	// The private 0700 directory controls endpoint access. Preserve the socket's
	// creation mode instead of chmod by pathname (which could follow a replacement).
	socketInfo, err := os.Lstat(config.path)
	if err != nil || !safeSocket(socketInfo) {
		_ = listener.Close()
		return nil, listenSocketQualify, refused
	}
	selectedCtx, cancel := context.WithCancel(ctx)
	owned := &Listener{
		config:      config,
		root:        root,
		rootInfo:    info,
		socketInfo:  socketInfo,
		listener:    listener,
		ctx:         selectedCtx,
		cancel:      cancel,
		connections: make(map[*net.UnixConn]bool),
		acceptDone:  make(chan struct{}),
		closeDone:   make(chan struct{}),
	}
	go owned.accept()
	go func() { <-selectedCtx.Done(); owned.beginClose() }()
	return owned, listenReady, nil
}
