package codex

// childPath is the whole PATH the proxy gets: nothing is inherited. Linux has
// no Homebrew prefix, so only the fixed system directories are listed.
const childPath = "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

// daemonTemporary is where Codex keeps the sockets that its links lead to.
const daemonTemporary = "/tmp"
