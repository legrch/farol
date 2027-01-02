package proxyfixture

// TemporaryRoot is this system's physical shared temporary directory, short
// enough for a Unix socket path below it.
const TemporaryRoot = "/private/tmp"

// Path is written out so a changed ChildPath cannot change what is expected.
const Path = "PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
