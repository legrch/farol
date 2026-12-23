package continuity

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"
)

func sum(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func TestUploads(t *testing.T) {
	now := time.Unix(1000, 0)
	u := newUploads()
	u.now = func() time.Time { return now }
	data := bytes.Repeat([]byte("x"), partBytes+10)
	send := func(key string, sha string) string {
		t.Helper()
		id, ok := u.open(key, len(data), sha)
		if !ok || !u.part(id, 0, data[:partBytes]) || !u.part(id, 1, data[partBytes:]) {
			t.Fatal("upload refused")
		}
		return id
	}
	id := send("chat", sum(data))
	if got, ok := u.take(id, "chat"); !ok || !bytes.Equal(got, data) {
		t.Fatal("a whole upload is handed out")
	}
	if _, ok := u.take(id, "chat"); ok {
		t.Fatal("an upload is used once")
	}
	if _, ok := u.take(send("chat", sum(nil)), "chat"); ok {
		t.Fatal("a wrong digest")
	}
	id = send("chat", sum(data))
	if _, ok := u.take(id, "other"); ok {
		t.Fatal("another chat takes nothing")
	}
	if next := send("chat", sum(data)); next == id {
		t.Fatal("a new open replaces")
	}
	if _, ok := u.take(id, "chat"); ok {
		t.Fatal("the replaced upload is gone")
	}
	id = send("chat", sum(data))
	now = now.Add(uploadAge)
	if _, ok := u.take(id, "chat"); ok {
		t.Fatal("an old upload is dropped")
	}
	id, _ = u.open("chat", 3, sum([]byte("abc")))
	for _, bad := range []struct {
		index uint32
		data  []byte
	}{{1, []byte("a")}, {0, nil}, {0, []byte("abcd")}} {
		if u.part(id, bad.index, bad.data) {
			t.Fatal("a part out of order or bounds", bad)
		}
	}
	if _, ok := u.take(id, "chat"); ok {
		t.Fatal("an incomplete upload")
	}
	for _, length := range []int{0, uploadBytes + 1} {
		if _, ok := u.open("chat", length, ""); ok {
			t.Fatal("length", length)
		}
	}
	send("chat", sum(data))
	u.clear()
	if len(u.byKey) != 0 {
		t.Fatal("cleared")
	}
}
