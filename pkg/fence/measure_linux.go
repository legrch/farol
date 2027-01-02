package fence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Supported reports that this build can fence a command. Whether the running
// kernel can is decided at every start.
const Supported = true

// Survey measures the host. A host without a trusted shell offers none.
func Survey(ctx context.Context) (System, error) {
	engine, err := runningImage()
	if err != nil {
		return System{}, refuse(Executable)
	}
	tools, err := Tools(ctx)
	if err != nil {
		return System{}, err
	}
	s := System{
		Engine: engine,
		Tools:  tools,
		Files:  append([]File(nil), systemFiles...),
	}
	for _, path := range systemTrees {
		if owned(path) == nil {
			s.Trees = append(s.Trees, path)
		} else if info, err := os.Lstat(path); err == nil && info.IsDir() {
			return System{}, refuse(Executable) // A real one that others may write.
		}
	}
	if !s.Covers(Shell) {
		return System{}, refuse(Executable)
	}
	sites, _ := filepath.Glob(siteFiles)
	for _, path := range sites {
		s.Files = append(s.Files, File{Path: path})
	}
	for _, path := range searchPath {
		if resolved, err := filepath.EvalSymlinks(path); err == nil && owned(resolved) == nil {
			s.Path = append(s.Path, path)
		}
	}
	return s, nil
}

// Tools measures the shell and the tools again. Every start reads each of them
// whole, although their files seldom change: nothing cheaper proves as much.
// Size and times can repeat after a write within one tick of the file system's
// clock, stay behind a write through a mapping and follow a clock that was set
// back. The kernel's own proof, fs-verity, is not on a distribution's files.
func Tools(ctx context.Context) ([]Pin, error) {
	var out []Pin
	for index, path := range append([]string{Shell}, optionalTools...) {
		if ctx.Err() != nil {
			return nil, refuse(Admission)
		}
		pin, err := pinned(path)
		if err == nil {
			out = append(out, pin)
		} else if index == 0 || !os.IsNotExist(err) {
			return nil, refuse(Executable)
		}
	}
	return out, nil
}

// pinned measures the program behind a fixed name and its directories.
func pinned(path string) (Pin, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return Pin{}, err
	}
	for directory := filepath.Dir(resolved); ; directory = filepath.Dir(directory) {
		if err := owned(directory); err != nil {
			return Pin{}, err
		}
		if directory == "/" {
			break
		}
	}
	fd, err := openPlain(resolved, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return Pin{}, err
	}
	defer unix.Close(fd)
	digest, err := measured(fd)
	return Pin{
		Path:   resolved,
		SHA256: digest,
	}, err
}

// owned refuses a directory that is a link, not root's, or writable by others.
func owned(path string) error {
	var status unix.Stat_t
	if err := unix.Lstat(path, &status); err != nil {
		return err
	}
	if status.Mode&unix.S_IFMT != unix.S_IFDIR || status.Uid != 0 || status.Mode&0o022 != 0 {
		return unix.EACCES
	}
	return nil
}

// runningImage is the engine's own file, read from the running process.
func runningImage() (Pin, error) {
	path, err := os.Executable()
	if err != nil {
		return Pin{}, err
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	image, err := os.Open("/proc/self/exe")
	if err != nil {
		return Pin{}, err
	}
	defer image.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, image); err != nil {
		return Pin{}, err
	}
	return Pin{
		Path:   path,
		SHA256: hex.EncodeToString(hash.Sum(nil)),
	}, nil
}
