package main

import (
	"io"
	"testing"
	"time"
)

func TestFixtureServesOverAStateDirectoryAndEndsWithItsPipe(t *testing.T) {
	input, send := io.Pipe()
	_, output := io.Pipe()
	done := make(chan int, 1)
	go func() {
		done <- run([]string{"serve", "--profile", "profile", "--state-directory", t.TempDir()}, input, output, io.Discard)
	}()
	if err := send.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("fixture did not end")
	}
}

func TestFixtureRefusesALaunchWithoutAStateDirectory(t *testing.T) {
	input, _ := io.Pipe()
	_, output := io.Pipe()
	for _, args := range [][]string{{"serve", "--profile", "profile"}, {"--state-directory"}, {"--state-directory", "relative"}} {
		if code := run(args, input, output, io.Discard); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
}
