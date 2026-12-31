package fence

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Pin is one measured executable.
type Pin struct{ Path, SHA256 string }

// Access is what the command may do below one approved directory.
type Access string

const (
	// Read allows reading and executing.
	Read Access = "read"
	// Write adds creating, changing and removing.
	Write Access = "write"
	// Private is the command's own temporary directory: read and write, never
	// execute.
	Private Access = "private"
)

// Tree is one approved directory and the object it was measured to be.
type Tree struct {
	Path          string
	Device, Inode uint64
	Access        Access
}

// File is one file or device outside every tree. A file that is missing or is a
// link when the command starts is left out, which grants less.
type File struct {
	Path  string
	Write bool
}

// Shield is a place no tree may reach. Landlock only adds rights below a
// directory and cannot take a part of it back, so a plan whose trees reach a
// shield is refused and never runs with the shield ignored. WriteOnly shields
// may be read.
type Shield struct {
	Path      string
	WriteOnly bool
}

// Plan is the whole fence of one command. What it does not name is denied.
type Plan struct {
	Executable             Pin
	Arguments, Environment []string
	Cwd                    string
	// System are the root-owned directories a command reads and executes.
	System  []string
	Files   []File
	Roots   []Tree
	Scratch Tree
	Shields []Shield
	// Budget ends the command when the engine itself did not.
	Budget time.Duration
}

const (
	maximumPlan      = 4 * 1024 * 1024
	maximumArguments = 128 * 1024
)

var errFrame = errors.New("fence: invalid frame")

func plainPath(path string) bool {
	return len(path) > 1 && len(path) <= 4096 && filepath.IsAbs(path) && filepath.Clean(path) == path &&
		utf8.ValidString(path) && !strings.ContainsRune(path, 0)
}

// within reports that path is root or lies below it.
func within(root, path string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/")
}

func overlap(a, b string) bool {
	return within(a, b) || within(b, a)
}

// home is the approved root that holds the working directory.
func (p Plan) home() (Tree, bool) {
	for _, root := range p.Roots {
		if within(root.Path, p.Cwd) {
			return root, true
		}
	}
	return Tree{}, false
}

// writable are the trees the command may change.
func (p Plan) writable() []Tree {
	out := []Tree{p.Scratch}
	for _, root := range p.Roots {
		if root.Access == Write {
			out = append(out, root)
		}
	}
	return out
}

// check refuses a plan the kernel could not enforce as written.
func (p Plan) check() error {
	digest, err := hex.DecodeString(p.Executable.SHA256)
	if err != nil || len(digest) != 32 || !plainPath(p.Executable.Path) || p.Budget <= 0 {
		return refuse(Admission)
	}
	total := 0
	for _, value := range append(append([]string(nil), p.Arguments...), p.Environment...) {
		if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return refuse(Admission)
		}
		total += len(value)
	}
	if total > maximumArguments || len(p.Roots) == 0 || len(p.Roots) > 64 || len(p.System) == 0 {
		return refuse(Admission)
	}
	if p.Scratch.Access != Private || !plainPath(p.Scratch.Path) || p.Scratch.Inode == 0 {
		return refuse(Confined)
	}
	for _, root := range p.Roots {
		if !plainPath(root.Path) || root.Inode == 0 || root.Access != Read && root.Access != Write || overlap(root.Path, p.Scratch.Path) {
			return refuse(Confined)
		}
	}
	for _, path := range p.System {
		if !plainPath(path) || within(p.Scratch.Path, path) {
			return refuse(Confined)
		}
		for _, root := range p.Roots {
			// A tree above the system directories would make them writable.
			if root.Access == Write && within(root.Path, path) {
				return refuse(Confined)
			}
		}
	}
	for _, file := range p.Files {
		if !plainPath(file.Path) {
			return refuse(Confined)
		}
	}
	for _, shield := range p.Shields {
		if !plainPath(shield.Path) || overlap(shield.Path, p.Scratch.Path) || !p.clear(shield) {
			return refuse(Confined)
		}
	}
	if _, ok := p.home(); !ok || !plainPath(p.Cwd) {
		return refuse(Cwd)
	}
	return nil
}

// clear reports that no tree reaches shield.
func (p Plan) clear(shield Shield) bool {
	for _, root := range p.Roots {
		if root.Access == Write && overlap(root.Path, shield.Path) || !shield.WriteOnly && overlap(root.Path, shield.Path) {
			return false
		}
	}
	if shield.WriteOnly {
		return true
	}
	for _, path := range p.System {
		if overlap(path, shield.Path) {
			return false
		}
	}
	for _, file := range p.Files {
		if overlap(file.Path, shield.Path) {
			return false
		}
	}
	return true
}

// nested reports a mount below one of the trees, or a table that cannot be
// read. A Landlock right follows a mount into another filesystem, and the
// approval of a directory does not name what is mounted inside it.
func nested(table string, trees []Tree) bool {
	if table == "" {
		return true
	}
	for _, line := range strings.Split(strings.TrimSuffix(table, "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return true
		}
		mounted, ok := unescape(fields[4])
		if !ok {
			return true
		}
		for _, tree := range trees {
			if mounted != tree.Path && within(tree.Path, mounted) {
				return true
			}
		}
	}
	return false
}

// unescape reads the octal escapes of the kernel's mount table.
func unescape(value string) (string, bool) {
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] != '\\' {
			out.WriteByte(value[i])
			continue
		}
		if i+3 >= len(value) {
			return "", false
		}
		n, err := strconv.ParseUint(value[i+1:i+4], 8, 8)
		if err != nil {
			return "", false
		}
		out.WriteByte(byte(n))
		i += 3
	}
	return out.String(), true
}

// A frame is a length and one JSON value.
func writeFrame(w io.Writer, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil || len(encoded) > maximumPlan {
		return errFrame
	}
	_, err = w.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(encoded))), encoded...))
	return err
}

func readFrame(r io.Reader, value any) error {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return err
	}
	length := binary.BigEndian.Uint32(size[:])
	if length == 0 || length > maximumPlan {
		return errFrame
	}
	encoded := make([]byte, length)
	if _, err := io.ReadFull(r, encoded); err != nil {
		return err
	}
	return json.Unmarshal(encoded, value)
}

// report is one message of the supervisor to the engine.
type report struct {
	State  string
	Reason string `json:",omitempty"`
	Code   *int   `json:",omitempty"`
	Signal int    `json:",omitempty"`
	Clean  bool   `json:",omitempty"`
	Left   bool   `json:",omitempty"`
}

const (
	reportArmed    = "armed"
	reportRefused  = "refused"
	reportLost     = "lost"
	reportStarted  = "started"
	reportStopping = "stopping"
	reportExited   = "exited"
	reportSettled  = "settled"
)

// What the engine tells the supervisor after the plan. The end of the stream
// means that the engine is gone.
const (
	controlGo   = 'g'
	controlStop = 's'
)
