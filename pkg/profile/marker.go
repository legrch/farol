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

// head reads at most one byte more than a marker may hold.
func head(fd int) ([]byte, error) {
	raw := make([]byte, markerMax+1)
	count, err := unix.Pread(fd, raw, 0)
	if err != nil {
		return nil, err
	}
	return raw[:count], nil
}

// Recorded is the Computer ID that the marker of a state directory already
// names, or nothing. A first run that stopped between the profile and the
// settings must name the same Computer again. Anything unreadable answers
// nothing and is left to Open, which refuses it.
func Recorded(stateDirectory string) string {
	fd, err := peek(stateDirectory)
	if err != nil {
		return ""
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || uint32(stat.Mode)&unix.S_IFMT != unix.S_IFREG {
		return ""
	}
	raw, err := head(fd)
	if err != nil {
		return ""
	}
	id, ok := field(raw, "computerId")
	if !ok || !opaque.MatchString(id) {
		return ""
	}
	return id
}

// peek opens the marker to read it only, without a link anywhere on the way and
// without asking for ownership or mode.
func peek(stateDirectory string) (int, error) {
	root := filepath.Join(stateDirectory, directory)
	for _, path := range []string{stateDirectory, root} {
		fd, err := unix.Open(path, OpenFlags, 0)
		if err != nil {
			return -1, err
		}
		physical, err := Native{}.PhysicalPath(fd)
		_ = unix.Close(fd)
		if err != nil || physical != path {
			return -1, errors.Join(Fail(Storage), err)
		}
	}
	return unix.Open(filepath.Join(root, markerName), markerOpen, 0)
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

// refuseNewer refuses a marker that a newer build wrote, and one too large to be
// read. Every other state is left to the full check; a special file never blocks.
func refuseNewer(root int) error {
	fd, err := unix.Openat(root, markerName, markerOpen, 0)
	if err != nil {
		return nil
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}
	if uint32(stat.Mode)&unix.S_IFMT != unix.S_IFREG {
		return nil
	}
	raw, err := head(fd)
	if err != nil {
		return err
	}
	if stat.Size > markerMax || len(raw) > markerMax {
		return Fail(Storage)
	}
	if schema, ok := field(raw, "schema"); ok && newer(schema) {
		return Fail(Newer)
	}
	return nil
}

// marker is the full check of a written marker: this user's one regular private
// file, stable while it is read, of a known schema and of this Computer.
func (o opener) marker(root int, computerID string) (profileID string, version int, err error) {
	fd, err := unix.Openat(root, markerName, markerOpen, 0)
	if err != nil {
		return "", 0, err
	}
	defer unix.Close(fd)
	var before, after unix.Stat_t
	if err := unix.Fstat(fd, &before); err != nil {
		return "", 0, err
	}
	if uint32(before.Mode)&unix.S_IFMT != unix.S_IFREG || before.Nlink != 1 || before.Uid != (Native{}).Uid() ||
		uint32(before.Mode)&0777 != 0600 || before.Size > markerMax {
		return "", 0, Fail(Storage)
	}
	if err := o.at("reading"); err != nil {
		return "", 0, err
	}
	raw, err := head(fd)
	if err != nil {
		return "", 0, err
	}
	if err := unix.Fstat(fd, &after); err != nil {
		return "", 0, err
	}
	if int64(len(raw)) != before.Size || before.Size != after.Size || before.Mtim != after.Mtim || before.Ctim != after.Ctim || before.Nlink != after.Nlink {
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
