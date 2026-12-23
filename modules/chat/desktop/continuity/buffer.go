package continuity

// What is too large for one frame arrives in parts: the desktop states the
// length and digest of the exact bytes, sends them in order and then names the
// upload. One upload is kept per key, checked before use and used once.

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"sync"
	"time"
)

const (
	// partBytes is one part, before its base64 spelling.
	partBytes = 256 << 10
	// uploadBytes bounds one upload. The record the bytes become has its own
	// smaller bound, which the store applies.
	uploadBytes = 2 << 20
	uploadCount = 64
	uploadAge   = time.Minute
)

type upload struct {
	id, key, sha string
	length       int
	parts        uint32
	data         []byte
	opened       time.Time
}

type uploads struct {
	mu    sync.Mutex
	byKey map[string]*upload
	last  uint64
	// now is the clock of the expiry; tests set it.
	now func() time.Time
}

func newUploads() *uploads { return &uploads{byKey: map[string]*upload{}, now: time.Now} }

// expire drops what was opened too long ago. The lock is held.
func (u *uploads) expire() {
	for key, held := range u.byKey {
		if u.now().Sub(held.opened) >= uploadAge {
			delete(u.byKey, key)
		}
	}
}

// open starts an upload of a key in place of the one it had.
func (u *uploads) open(key string, length int, sha string) (string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.expire()
	delete(u.byKey, key)
	if length < 1 || length > uploadBytes || len(u.byKey) >= uploadCount {
		return "", false
	}
	u.last++
	id := strconv.FormatUint(u.last, 10)
	u.byKey[key] = &upload{id: id, key: key, sha: sha, length: length, opened: u.now()}
	return id, true
}

func (u *uploads) find(id string) *upload {
	for _, held := range u.byKey {
		if held.id == id {
			return held
		}
	}
	return nil
}

// part appends the next part of an upload.
func (u *uploads) part(id string, index uint32, data []byte) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.expire()
	held := u.find(id)
	if held == nil || index != held.parts || len(data) == 0 || len(data) > partBytes || len(held.data)+len(data) > held.length {
		return false
	}
	held.data, held.parts = append(held.data, data...), held.parts+1
	return true
}

// take hands out the bytes of a whole upload of a key, once.
func (u *uploads) take(id, key string) ([]byte, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.expire()
	held := u.byKey[key]
	if held == nil || held.id != id {
		return nil, false
	}
	delete(u.byKey, key)
	sum := sha256.Sum256(held.data)
	if len(held.data) != held.length || hex.EncodeToString(sum[:]) != held.sha {
		return nil, false
	}
	return held.data, true
}

func (u *uploads) clear() {
	u.mu.Lock()
	defer u.mu.Unlock()
	clear(u.byKey)
}
