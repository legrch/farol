//go:build darwin || linux

package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"

	"golang.org/x/sys/unix"
)

// The profile's marker names its schema, its profile and its Computer.
const (
	markerName = "profile.json"
	markerMax  = 4096
	markerOpen = unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
)

// The highest profile schema this build reads is 2. Canonical decimal, any
// number of digits: a huge version is still newer.
var markerSchema = regexp.MustCompile(`^farol-native-profile/([1-9][0-9]*)$`)

func newer(schema string) bool {
	found := markerSchema.FindStringSubmatch(schema)
	return found != nil && (len(found[1]) > 1 || found[1][0] > '2')
}

// openMarker opens the marker of the profile's directory to read it.
func (o opener) openMarker(root int) (int, error) {
	if err := o.at("opening"); err != nil {
		return -1, err
	}
	return unix.Openat(root, markerName, markerOpen, 0)
}

// settled reads the whole of a marker, a regular file of at most markerMax
// bytes that stays as it was while it is read. A short, long or changing read
// is a refusal, never a shorter marker.
func (o opener) settled(fd int) (raw []byte, before, after unix.Stat_t, err error) {
	if err = unix.Fstat(fd, &before); err != nil {
		return
	}
	if uint32(before.Mode)&unix.S_IFMT != unix.S_IFREG || before.Size > markerMax {
		err = Fail(Storage)
		return
	}
	if err = o.at("reading"); err != nil {
		return
	}
	read := o.read
	if read == nil {
		read = func(fd int, into []byte) (int, error) { return unix.Pread(fd, into, 0) }
	}
	raw = make([]byte, markerMax+1)
	count, err := read(fd, raw)
	if err != nil {
		return
	}
	if err = unix.Fstat(fd, &after); err != nil {
		return
	}
	if int64(count) != before.Size || before.Size != after.Size || before.Mtim != after.Mtim {
		err = Fail(Storage)
		return
	}
	return raw[:count], before, after, nil
}

// Recorded is the Computer ID that the marker of a state directory already
// names, or nothing. A first run that stopped between the profile and the
// settings must name the same Computer again. Anything unreadable answers
// nothing and is left to Open, which refuses it.
func Recorded(stateDirectory string) string {
	o := opener{}
	root, err := peek(stateDirectory)
	if err != nil {
		return ""
	}
	defer unix.Close(root)
	fd, err := o.openMarker(root)
	if err != nil {
		return ""
	}
	defer unix.Close(fd)
	raw, _, _, err := o.settled(fd)
	if err != nil {
		return ""
	}
	id, ok := field(raw, "computerId")
	if !ok || !opaque.MatchString(id) {
		return ""
	}
	return id
}

// RefuseNewer refuses a state directory whose profile a newer build wrote, or
// whose marker is there and cannot be read. It makes nothing.
func RefuseNewer(stateDirectory string) error {
	root, err := peek(stateDirectory)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return refusal(err)
	}
	defer unix.Close(root)
	if err := (opener{}).preflight(root, ""); err != nil {
		return refusal(err)
	}
	return nil
}

// peek opens the profile's directory to read it only, without a link anywhere
// on the way and without asking for ownership or mode.
func peek(stateDirectory string) (int, error) {
	root := -1
	for _, path := range []string{stateDirectory, filepath.Join(stateDirectory, directory)} {
		if root >= 0 {
			_ = unix.Close(root)
		}
		fd, err := unix.Open(path, OpenFlags, 0)
		if err != nil {
			return -1, err
		}
		root = fd
		physical, err := Native{}.PhysicalPath(fd)
		if err != nil || physical != path {
			_ = unix.Close(fd)
			return -1, errors.Join(Fail(Storage), err)
		}
	}
	return root, nil
}

// field is one string member of a JSON object.
func field(raw []byte, name string) (string, bool) {
	var members map[string]json.RawMessage
	var value string
	if json.Unmarshal(raw, &members) != nil || json.Unmarshal(members[name], &value) != nil {
		return "", false
	}
	return value, true
}

// preflight refuses, before anything is made, a marker that nothing may be
// provisioned beside: one that is there and cannot be read whole, one a newer
// build wrote and, where computerID is given, one of another Computer. Only a
// missing marker is absence; a cut one says nothing and passes.
func (o opener) preflight(root int, computerID string) error {
	fd, err := o.openMarker(root)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	raw, _, _, err := o.settled(fd)
	if err != nil {
		return err
	}
	if schema, ok := field(raw, "schema"); ok && newer(schema) {
		return Fail(Newer)
	}
	if recorded, ok := field(raw, "computerId"); ok && computerID != "" && recorded != computerID {
		return Fail(Storage)
	}
	return nil
}

// marker is the full check of a written marker: this user's one regular private
// file, stable while it is read, of a known schema and of this Computer.
func (o opener) marker(root int, computerID string) (profileID string, version int, err error) {
	fd, err := o.openMarker(root)
	if err != nil {
		return "", 0, err
	}
	defer unix.Close(fd)
	raw, before, after, err := o.settled(fd)
	if err != nil {
		return "", 0, err
	}
	if before.Nlink != 1 || before.Uid != (Native{}).Uid() || uint32(before.Mode)&0777 != 0600 ||
		before.Ctim != after.Ctim || before.Nlink != after.Nlink {
		return "", 0, Fail(Storage)
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(bytes.TrimSpace(raw), &members) != nil {
		return "", 0, Fail(Storage)
	}
	schema, _ := field(raw, "schema")
	if newer(schema) {
		return "", 0, Fail(Newer)
	}
	computer, _ := field(raw, "computerId")
	profileID, _ = field(raw, "profileId")
	switch schema {
	case "farol-native-profile/1":
		version = 1
	case "farol-native-profile/2":
		version = 2
	}
	if version == 0 || len(members) != 3 || computer != computerID || !opaque.MatchString(profileID) {
		return "", 0, Fail(Storage)
	}
	return profileID, version, nil
}
