package selftest

import "testing"

func TestValidGitVersionIsBoundedAndNotRepositoryProof(t *testing.T) {
	for _, value := range []string{"git version 2.45.0\n", "git version 2.39.3 (Apple Git-145)\n"} {
		if !validGitVersion([]byte(value)) {
			t.Fatal("valid version refused", value)
		}
	}
	for _, value := range []string{"", "git version \n", "git version unknown\n", "git version 2\nprivate\n", "git version 2\x00\n", "git version 2"} {
		if validGitVersion([]byte(value)) {
			t.Fatal("invalid version accepted", value)
		}
	}
	tooLong := append([]byte("git version 2"), make([]byte, 512)...)
	tooLong = append(tooLong, '\n')
	if validGitVersion(tooLong) || validGitVersion([]byte{'g', 'i', 't', ' ', 'v', 'e', 'r', 's', 'i', 'o', 'n', ' ', '2', 0xff, '\n'}) {
		t.Fatal("oversized or malformed output accepted")
	}
}

func TestMatchesOutputRequiresCompleteStreams(t *testing.T) {
	zero := 0
	read := ShellRead{ExitCode: &zero, StdoutBase64: "ZmFyb2wgc2VsZi10ZXN0Cg==", StdoutNext: 16, StdoutBytes: 16}
	if !read.MatchesOutput(false) || read.MatchesOutput(true) {
		t.Fatal("wrong check accepted")
	}
	read.StderrBytes = 1
	if read.MatchesOutput(false) {
		t.Fatal("accepted incomplete stderr")
	}
}
