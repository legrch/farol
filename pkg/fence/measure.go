package fence

import "path/filepath"

// System is what a host offers every fenced command: the running engine and
// the tools, all measured at fixed root-owned paths, never found by a PATH.
type System struct {
	Engine Pin
	// Tools are the shell first, then the tools that exist.
	Tools []Pin
	// Trees are read and executed, Files read; Path is the command's PATH.
	Trees []string
	Files []File
	Path  []string
}

// Shell is the one shell a command starts in.
const Shell = "/usr/bin/bash"

// optionalTools are pinned when the host has them.
var optionalTools = []string{"/usr/bin/sh", "/usr/bin/git", "/usr/bin/python3", "/usr/bin/env"}

// systemTrees hold the loader, the libraries and the tools. On a host with a
// merged /usr all but the first are links into it and are left out.
var systemTrees = []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64"}

// searchPath is the PATH a command gets, less the directories another user may
// write.
var searchPath = []string{"/usr/local/bin", "/usr/bin", "/bin"}

// systemFiles are the public files outside those trees that the loader, the C
// library, Git and Python read before the command's own work.
var systemFiles = []File{
	{
		Path:  "/dev/null",
		Write: true,
	}, {Path: "/dev/zero"}, {Path: "/dev/random"}, {Path: "/dev/urandom"},
	{Path: "/etc/ld.so.cache"}, {Path: "/etc/nsswitch.conf"}, {Path: "/etc/passwd"}, {Path: "/etc/group"},
	{Path: "/etc/ssl/openssl.cnf"}, {Path: "/etc/localtime"},
}

// siteFiles are what Debian's Python imports from /etc.
const siteFiles = "/etc/python3.[0-9]*/sitecustomize.py"

// Covers reports that the measured trees hold path.
func (s System) Covers(path string) bool {
	for _, tree := range s.Trees {
		if within(tree, filepath.Clean(path)) {
			return true
		}
	}
	return false
}
