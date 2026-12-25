// For tests whose workspace ports are fakes: the identity only satisfies the
// approval shape and proves nothing about a real folder.
export const SYNTHETIC_ROOT_IDENTITY = Object.freeze({
  device: "1",
  inode: "2",
});
