//go:build darwin || linux

package socket

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/envelope"
)

// Listener is one backend-owned endpoint for one selected lifetime.
// It never reopens a retained root or accepts a caller-selected endpoint path.
type Listener struct {
	config               listenerConfig
	root                 string
	rootInfo, socketInfo os.FileInfo
	// launch is the file a publication created, zero where it created none. The
	// publisher writes it, and Retire reads it once that worker has ended.
	launch               fileIdentity
	listener             *net.UnixListener
	ctx                  context.Context
	cancel               context.CancelFunc
	mu                   sync.Mutex
	connections          map[*net.UnixConn]bool
	closing              bool
	launchAttempted      bool
	beforeLaunchOpen     func() // Test-only substitution seam, before descriptor-relative create.
	beforeLaunchReadback func() // Test-only mutation seam, after the complete write and sync.
	acceptDone           chan struct{}
	workers              sync.WaitGroup
	closeOnce            sync.Once
	closeDone            chan struct{}
	closeErr             error
}

// fileIdentity is one file's device and inode. No file has the zero value.
type fileIdentity struct{ device, inode uint64 }

// PublishLaunch writes once relative to the captured private root descriptor.
// Pathname substitution can refuse publication but cannot redirect secret bytes.
// The file and any partial attempt stay until Retire; this method never retries,
// chmods, renames or unlinks. Close waits for this original publisher as a worker.
func (s *Listener) PublishLaunch(ctx context.Context, data []byte) (publishedPath string, publishedDigest string, result error) {
	refused := s.config.endpoint.refusal()
	if ctx == nil || ctx.Err() != nil || len(data) == 0 || len(data) > 16384 {
		return "", "", refused
	}
	s.mu.Lock()
	if s.closing || s.launchAttempted {
		s.mu.Unlock()
		return "", "", refused
	}
	s.launchAttempted = true
	s.workers.Add(1)
	s.mu.Unlock()
	defer s.workers.Done()
	current := func() bool { return ctx.Err() == nil && s.ctx.Err() == nil && s.pathsCurrent() }
	if !current() {
		return "", "", refused
	}
	rootFD, err := unix.Open(s.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", "", refused
	}
	defer func() {
		if unix.Close(rootFD) != nil {
			result = refused
		}
	}()
	var rootStat unix.Stat_t
	expected := s.rootInfo.Sys().(*syscall.Stat_t)
	if unix.Fstat(rootFD, &rootStat) != nil || uint64(rootStat.Dev) != uint64(expected.Dev) || rootStat.Ino != expected.Ino || rootStat.Mode&07777 != 0700 || rootStat.Uid != uint32(os.Getuid()) {
		return "", "", refused
	}
	if s.beforeLaunchOpen != nil {
		s.beforeLaunchOpen()
	}
	name := s.config.endpoint.Launch
	fd, err := unix.Openat(rootFD, name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0600)
	if err != nil {
		return "", "", refused
	}
	file := os.NewFile(uintptr(fd), name)
	defer func() {
		if file.Close() != nil {
			result = refused
		}
	}()
	var made unix.Stat_t
	if unix.Fstat(fd, &made) != nil {
		return "", "", refused
	}
	s.launch = fileIdentity{uint64(made.Dev), made.Ino}
	check := func(size int64) bool {
		var held, entry unix.Stat_t
		return unix.Fstat(fd, &held) == nil && unix.Fstatat(rootFD, name, &entry, unix.AT_SYMLINK_NOFOLLOW) == nil &&
			held.Dev == entry.Dev && held.Ino == entry.Ino && held.Mode&unix.S_IFMT == unix.S_IFREG && held.Mode&07777 == 0600 &&
			held.Uid == uint32(os.Getuid()) && held.Nlink == 1 && held.Size == size && entry.Size == size && current()
	}
	// Qualify the created descriptor AND its anchored entry before writing secrets.
	if !check(0) {
		return "", "", refused
	}
	if n, err := file.Write(data); err != nil || n != len(data) {
		return "", "", refused
	}
	if file.Sync() != nil || !check(int64(len(data))) {
		return "", "", refused
	}
	if s.beforeLaunchReadback != nil {
		s.beforeLaunchReadback()
	}
	// Read one extra byte: an equal prefix is not an exact publication.
	readback := make([]byte, len(data)+1)
	if n, err := file.ReadAt(readback, 0); err != io.EOF || n != len(data) || !bytes.Equal(readback[:n], data) || !check(int64(len(data))) {
		return "", "", refused
	}
	if unix.Fsync(rootFD) != nil || !check(int64(len(data))) {
		return "", "", refused
	}
	digest := sha256.Sum256(data)
	return filepath.Join(s.root, name), hex.EncodeToString(digest[:]), nil
}

// Listen creates a fresh private socket for the exact existing backend and owner.
// A refused startup releases only its own identified entries.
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

// String exposes only fixed diagnostic labels, never startup inputs or OS errors.
func (stage listenStage) String() string {
	switch stage {
	case listenReady:
		return "ready"
	case listenContext:
		return "context"
	case listenEntropy:
		return "entropy"
	case listenConfigPreflight:
		return "config-preflight"
	case listenRootCreate:
		return "root-create"
	case listenRootQualify:
		return "root-qualify"
	case listenEndpointConfig:
		return "endpoint-config"
	case listenSocketListen:
		return "socket-listen"
	case listenSocketQualify:
		return "socket-qualify"
	case listenSocketPermission:
		return "socket-listen-permission"
	case listenSocketPathTooLong:
		return "socket-listen-path-too-long"
	case listenSocketAddressInUse:
		return "socket-listen-address-in-use"
	default:
		return "unknown"
	}
}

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
	config := listenerConfig{endpoint: endpoint, path: socketParent + "/pending.sock", token: hex.EncodeToString(secret[:]), published: maps.Clone(published), methods: selected, sessions: sessions}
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
	owned, stage := bind(config, root, safeSocket)
	if stage != listenReady {
		return nil, stage, refused
	}
	owned.ctx, owned.cancel = context.WithCancel(ctx)
	owned.connections = make(map[*net.UnixConn]bool)
	owned.acceptDone = make(chan struct{})
	owned.closeDone = make(chan struct{})
	go owned.accept()
	go func() { <-owned.ctx.Done(); owned.beginClose() }()
	return owned, listenReady, nil
}

// bind owns the fresh directory until it hands a qualified listener to listen.
func bind(config listenerConfig, root string, qualify func(os.FileInfo) bool) (*Listener, listenStage) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, listenRootQualify
	}
	owned := &Listener{config: config, root: root, rootInfo: info}
	defer func() {
		if owned.listener == nil {
			owned.remove()
		}
	}()
	if !safeRoot(root, info) {
		return nil, listenRootQualify
	}
	owned.config.path = filepath.Join(root, config.endpoint.Socket)
	if validateListener(owned.config) != nil {
		return nil, listenEndpointConfig
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: owned.config.path, Net: "unix"})
	if err != nil {
		return nil, socketFailure(err)
	}
	listener.SetUnlinkOnClose(false)
	// The private directory controls access. Never chmod a pathname.
	owned.socketInfo, err = os.Lstat(owned.config.path)
	if err != nil || !qualify(owned.socketInfo) {
		_ = listener.Close()
		return nil, listenSocketQualify
	}
	owned.listener = listener
	return owned, listenReady
}

// Address is where the listener serves, and the token it asks for.
func (s *Listener) Address() (path, token string) { return s.config.path, s.config.token }
func safeRoot(path string, info os.FileInfo) bool {
	if info == nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Getuid()) {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	return err == nil && real == path
}
func safeSocket(info os.FileInfo) bool {
	if info == nil || info.Mode()&os.ModeSocket == 0 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Getuid()) && stat.Nlink == 1
}
func (s *Listener) pathsCurrent() bool {
	root, err := os.Lstat(s.root)
	if err != nil || !safeRoot(s.root, root) || !os.SameFile(s.rootInfo, root) {
		return false
	}
	socket, err := os.Lstat(s.config.path)
	return err == nil && safeSocket(socket) && os.SameFile(s.socketInfo, socket)
}

// stickyRoot reports a shared directory only root may replace entries of: a
// real directory, owned by root, with the sticky bit.
func stickyRoot(info os.FileInfo) bool {
	if info == nil || !info.IsDir() || info.Mode()&os.ModeSticky == 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0
}

func sameUser(connection *net.UnixConn) bool {
	return admittedPeer(connection, systemPeer)
}

// admittedPeer admits only a peer that peer names as the current user; a peer it
// cannot name is refused.
func admittedPeer(connection *net.UnixConn, peer func(fd int) (uint32, bool)) bool {
	raw, err := connection.SyscallConn()
	if err != nil {
		return false
	}
	accepted := false
	err = raw.Control(func(fd uintptr) {
		uid, ok := peer(int(fd))
		accepted = ok && uid == uint32(os.Getuid())
	})
	return err == nil && accepted
}
func (s *Listener) accept() {
	defer close(s.acceptDone)
	for {
		connection, err := s.listener.AcceptUnix()
		if err != nil {
			s.beginClose()
			return
		}
		s.mu.Lock()
		if s.closing || len(s.connections) >= 32 {
			s.mu.Unlock()
			_ = connection.Close()
			continue
		}
		s.connections[connection] = true
		s.workers.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.workers.Done()
			defer func() { _ = connection.Close(); s.mu.Lock(); delete(s.connections, connection); s.mu.Unlock() }()
			if !s.pathsCurrent() || !sameUser(connection) {
				return
			}
			_ = serveConnection(s.ctx, connection, s.config)
		}()
	}
}
func (s *Listener) beginClose() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closing = true
		s.cancel()
		_ = s.listener.Close()
		for connection := range s.connections {
			_ = connection.Close()
		}
		s.mu.Unlock()
		go func() {
			defer close(s.closeDone)
			<-s.acceptDone
			s.workers.Wait()
			// Closing exact handles settles this listener, not filesystem retirement:
			// a client which still lives holds the launch file's path. Retire is the
			// separate step for when it is gone.
		}()
	})
}

// Close's deadline is an observation bound, never proof that handlers settled.
// A repeated Close only observes the original close attempt; it retries no IO.
// The private endpoint path is retained until Retire; success does not claim
// path removal.
func (s *Listener) Close(ctx context.Context) error {
	if s == nil {
		return errNoOwner
	}
	refused := s.config.endpoint.refusal()
	if ctx == nil {
		return refused
	}
	s.beginClose()
	select {
	case <-s.closeDone:
		return s.closeErr
	case <-ctx.Done():
		return errors.Join(refused, ctx.Err())
	}
}

// Retire removes a closed listener's private directory: its socket and launch
// file, then the directory itself. The caller has proven that nobody reads them
// again. Entries are removed only inside the directory this listener made, held
// by descriptor, only where they are the very files it made, and the directory
// goes only empty: a replacement, or a file somebody else put there, stays. A
// listener that has not closed is left alone.
func (s *Listener) Retire() {
	if s == nil {
		return
	}
	select {
	case <-s.closeDone:
	default:
		return
	}
	s.remove()
}

// An unpublished listener has no launch file. A failed identity observation
// gives no authority to unlink whatever now occupies the name.
func (s *Listener) remove() {
	if s.rootInfo == nil || !s.rootInfo.IsDir() {
		return
	}
	if s.socketInfo != nil || s.launch.inode != 0 {
		s.removeFiles()
	}
	if current, err := os.Lstat(s.root); err == nil && os.SameFile(s.rootInfo, current) {
		_ = unix.Rmdir(s.root)
	}
}

func (s *Listener) removeFiles() {
	root, err := unix.Open(s.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	defer unix.Close(root)
	var held unix.Stat_t
	made := s.rootInfo.Sys().(*syscall.Stat_t)
	if unix.Fstat(root, &held) != nil || uint64(held.Dev) != uint64(made.Dev) || held.Ino != made.Ino {
		return
	}
	removeEntry := func(name string, own fileIdentity) {
		var entry unix.Stat_t
		if own.inode != 0 && unix.Fstatat(root, name, &entry, unix.AT_SYMLINK_NOFOLLOW) == nil && (fileIdentity{uint64(entry.Dev), entry.Ino}) == own {
			_ = unix.Unlinkat(root, name, 0)
		}
	}
	if s.socketInfo != nil && s.socketInfo.Mode()&os.ModeSocket != 0 {
		socket := s.socketInfo.Sys().(*syscall.Stat_t)
		removeEntry(s.config.endpoint.Socket, fileIdentity{uint64(socket.Dev), socket.Ino})
	}
	removeEntry(s.config.endpoint.Launch, s.launch)
}
