package delivery

import (
	"os"
	"strconv"
	"testing"
	"time"
)

func TestTheBirthIsThatOfTheEntry(t *testing.T) {
	root := updateRoot(t)
	directory, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = directory.Close() }()
	is, _, uid, err := Metadata(int(directory.Fd()), ".")
	birth, parsed := strconv.ParseInt(is.Birth, 10, 64)
	if err != nil || parsed != nil || int(uid) != os.Getuid() || time.Since(time.Unix(0, birth)).Abs() > time.Hour {
		t.Fatal(is, uid, err)
	}
}
