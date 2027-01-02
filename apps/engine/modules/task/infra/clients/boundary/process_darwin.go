package boundary

// ChildPath is the whole PATH the proxy gets: nothing is inherited. It lists
// Homebrew first, where a Mac user's tools are installed.
const ChildPath = "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

// daemonTemporary is where Codex keeps the sockets that its links lead to.
const daemonTemporary = "/private/tmp"
