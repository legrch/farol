package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"
	"os"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// WorkReaders are the owning modules' decoders for already present bytes.
// Tasks and Journal report true only for a valid, drained record. No reader
// opens a store or applies defaults to a file it could not read.
type WorkReaders struct {
	Settings func([]byte) (*int64, error)
	Tasks    func([]byte) (bool, error)
	Journal  func(raw []byte, attempt string, allowSettled bool) (bool, error)
}

const (
	maxTasks      = 128 << 10
	maxSettings   = 256 << 10
	maxJournal    = 64 << 10
	maxAttempts   = 16384
	maxHistory    = 32 << 20
	attemptPrefix = "deep-test-"
)

type workObservation struct {
	sum      [sha256.Size]byte
	settings string
	routed   bool
	expiry   int64
}

// Inspect only checks saved desktop work. The caller must independently
// own the profile, fence Computer, and confirm the same closed lifetime.
func (r WorkReaders) Inspect(ctx context.Context, state *os.File) (*int64, error) {
	return r.inspect(ctx, state, nil, nil)
}

// InspectAfterDrain is reserved for the inner updater after Computer
// has drained. Bind the route to the exact settings saved in the backup,
// even if the original settings are restored before the next observation.
// Empty means the file was absent. The outer command uses strict Inspect.
func (r WorkReaders) InspectAfterDrain(ctx context.Context, state *os.File, settingsSHA256 string) (*int64, error) {
	return r.inspect(ctx, state, &settingsSHA256, nil)
}

func (r WorkReaders) inspect(ctx context.Context, state *os.File, saved *string, between func()) (*int64, error) {
	if state == nil || r.Settings == nil || r.Tasks == nil || r.Journal == nil {
		return nil, ErrDependency
	}
	if err := canceled(ctx); err != nil {
		return nil, err
	}
	raw, err := native(ctx).conn(state)
	if err != nil {
		return nil, nativeFailure(ctx, ErrDescriptor, err)
	}
	var first, second workObservation
	var observed error
	err = raw.Control(func(fd uintptr) {
		first, observed = r.scan(ctx, int(fd), saved != nil)
		if observed != nil {
			return
		}
		if between != nil {
			between()
		}
		second, observed = r.scan(ctx, int(fd), saved != nil)
	})
	if err != nil {
		return nil, nativeFailure(ctx, ErrDescriptor, err, observed)
	}
	if observed != nil {
		return nil, observed
	}
	if first != second || saved != nil && first.settings != *saved {
		return nil, ErrStateChanged
	}
	if err = canceled(ctx); err != nil {
		return nil, err
	}
	if !first.routed {
		return nil, nil
	}
	return &first.expiry, nil
}

func (r WorkReaders) scan(ctx context.Context, state int, allowSettled bool) (workObservation, error) {
	var out workObservation
	root, err := held(ctx, state, ErrStateChanged)
	if err != nil {
		return out, err
	}
	if !root.directory() || root.uid != uint32(unix.Geteuid()) || root.mode&0077 != 0 {
		return out, ErrStateChanged
	}
	stream := sha256.New()
	fingerprintName(stream, "", root)
	if err = workDirectory(ctx, state, "live-tasks", maxTasks, stream, r.Tasks); err != nil {
		return out, err
	}
	if err = workDirectory(ctx, state, "chatgpt-task-journal", maxJournal, stream, func(data []byte) (bool, error) {
		return r.Journal(data, "", false)
	}); err != nil {
		return out, err
	}
	names, err := attemptNames(ctx, state)
	if err != nil {
		return out, err
	}
	total := 0
	for _, name := range names {
		id := strings.TrimSuffix(strings.TrimPrefix(name, attemptPrefix), ".json")
		data, err := workBytes(ctx, state, name, min(maxJournal, maxHistory-total), stream)
		if err != nil {
			return out, err
		}
		if data == nil {
			return out, ErrStateChanged
		}
		total += len(data)
		drained, err := r.Journal(data, id, allowSettled)
		if err != nil {
			return out, err
		}
		if !drained {
			return out, ErrWorkPending
		}
	}
	// The old name blocks admission even when it is a link or FIFO.
	if _, exists, err := named(ctx, state, "product-settings.json", ErrStateChanged); err != nil {
		return out, err
	} else if exists {
		return out, ErrStateChanged
	}
	data, err := workBytes(ctx, state, "config.json", maxSettings, stream)
	if err != nil {
		return out, err
	}
	if data != nil {
		out.settings = settingsSHA256(data)
		expiry, err := r.Settings(data)
		if err != nil {
			return out, err
		}
		if expiry != nil {
			out.routed, out.expiry = true, *expiry
		}
	}
	end, err := held(ctx, state, ErrStateChanged)
	if err != nil {
		return out, err
	}
	if end != root {
		return out, ErrStateChanged
	}
	copy(out.sum[:], stream.Sum(nil))
	return out, canceled(ctx)
}

// CheckSettings compares the held profile's exact settings bytes with the
// backup digest. The caller retains exclusive profile custody and must check
// again at its effect boundary.
func CheckSettings(ctx context.Context, state *os.File, expected string) error {
	return checkSettings(ctx, state, expected, nil)
}

func checkSettings(ctx context.Context, state *os.File, expected string, between func()) error {
	if state == nil {
		return ErrDependency
	}
	if expected != "" {
		decoded, err := hex.DecodeString(expected)
		if err != nil || len(decoded) != sha256.Size || hex.EncodeToString(decoded) != expected {
			return ErrStateChanged
		}
	}
	if err := canceled(ctx); err != nil {
		return err
	}
	raw, err := native(ctx).conn(state)
	if err != nil {
		return nativeFailure(ctx, ErrDescriptor, err)
	}
	var observed error
	err = raw.Control(func(fd uintptr) {
		first, digest, e := observeSettings(ctx, int(fd))
		if e != nil {
			observed = e
			return
		}
		if between != nil {
			between()
		}
		second, nextDigest, e := observeSettings(ctx, int(fd))
		if e != nil {
			observed = e
			return
		}
		if first != second || digest != nextDigest || digest != expected {
			observed = ErrStateChanged
		}
	})
	if err != nil {
		return nativeFailure(ctx, ErrDescriptor, err, observed)
	}
	if observed != nil {
		return observed
	}
	return canceled(ctx)
}

func observeSettings(ctx context.Context, state int) ([sha256.Size]byte, string, error) {
	var result [sha256.Size]byte
	root, err := held(ctx, state, ErrStateChanged)
	if err != nil {
		return result, "", err
	}
	if !root.directory() || root.uid != uint32(unix.Geteuid()) || root.mode&0077 != 0 {
		return result, "", ErrStateChanged
	}
	if _, exists, err := named(ctx, state, "product-settings.json", ErrStateChanged); err != nil {
		return result, "", err
	} else if exists {
		return result, "", ErrStateChanged
	}
	stream := sha256.New()
	fingerprintName(stream, "", root)
	data, err := workBytes(ctx, state, "config.json", maxSettings, stream)
	if err != nil {
		return result, "", err
	}
	end, err := held(ctx, state, ErrStateChanged)
	if err != nil {
		return result, "", err
	}
	if end != root {
		return result, "", ErrStateChanged
	}
	copy(result[:], stream.Sum(nil))
	if data == nil {
		return result, "", canceled(ctx)
	}
	return result, settingsSHA256(data), canceled(ctx)
}

func settingsSHA256(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// ErrWorkPending means a valid record still needs a running owner.
const ErrWorkPending Code = "closed_work_pending"

func workDirectory(ctx context.Context, state int, name string, limit int, stream hash.Hash, read func([]byte) (bool, error)) error {
	fp, exists, err := named(ctx, state, name, ErrStateChanged)
	if err != nil {
		return err
	}
	fingerprintName(stream, name, fp)
	if !exists {
		return nil
	}
	if !fp.directory() || fp.uid != uint32(unix.Geteuid()) || fp.mode&0022 != 0 {
		return ErrStateChanged
	}
	return legacyDir(ctx, state, name, fp, func(fd int) error {
		data, err := workBytes(ctx, fd, name+".json", limit, stream)
		if err != nil || data == nil {
			return err
		}
		drained, err := read(data)
		if err != nil {
			return err
		}
		if !drained {
			return ErrWorkPending
		}
		return nil
	})
}

func workBytes(ctx context.Context, dir int, name string, limit int, stream hash.Hash) ([]byte, error) {
	fp, exists, err := named(ctx, dir, name, ErrStateChanged)
	if err != nil {
		return nil, err
	}
	fingerprintName(stream, name, fp)
	if !exists {
		return nil, nil
	}
	if !fp.privateRecord() || fp.size < 1 || fp.size > int64(limit) {
		return nil, ErrStateChanged
	}
	data, err := readRecord(ctx, dir, name, int(fp.size))
	if err != nil {
		return nil, nativeFailure(ctx, ErrStateChanged, err)
	}
	now, present, err := named(ctx, dir, name, ErrStateChanged)
	if err != nil {
		return nil, err
	}
	if !present || now != fp {
		return nil, ErrStateChanged
	}
	_, _ = stream.Write(data)
	return data, nil
}

// Reopening dot gives each scan its own directory position. Limit only the
// matching names. The state directory can also contain unrelated records.
func attemptNames(ctx context.Context, state int) (names []string, err error) {
	fd, err := native(ctx).openat(state, ".", dirFlags, 0)
	if err != nil {
		return nil, nativeFailure(ctx, ErrStateChanged, err)
	}
	dir := os.NewFile(uintptr(fd), "attempts")
	defer func() {
		if e := dir.Close(); e != nil {
			err = nativeFailure(ctx, ErrDescriptor, e, err)
		}
	}()
	for {
		if err = canceled(ctx); err != nil {
			return nil, err
		}
		batch, e := dir.Readdirnames(128)
		for _, name := range batch {
			if !strings.HasPrefix(name, attemptPrefix) {
				continue
			}
			// The journal reader validates the ID and binds it to the content.
			if len(names) == maxAttempts || len(name) != len(attemptPrefix)+36+len(".json") || !strings.HasSuffix(name, ".json") {
				return nil, ErrStateChanged
			}
			names = append(names, name)
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, nativeFailure(ctx, ErrStateChanged, e)
		}
	}
	slices.Sort(names)
	return names, nil
}
