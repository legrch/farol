package desktop

import (
	"runtime"
	"syscall"
	"testing"
)

func TestInheritedTakesOverBothPipes(t *testing.T) {
	if Inherited([2]int{}).Available() {
		t.Fatal("a channel without descriptors")
	}
	var written, read [2]int
	for _, ends := range []*[2]int{&written, &read} {
		if err := syscall.Pipe(ends[:]); err != nil {
			t.Fatal(err)
		}
	}
	defer syscall.Close(written[0])
	defer syscall.Close(read[1])
	// The desktop writes to the first and reads from the second.
	if got := Inherited([2]int{written[1], read[0]}).Available(); got != (runtime.GOOS == "darwin") {
		t.Fatalf("available: %v", got)
	}
}
