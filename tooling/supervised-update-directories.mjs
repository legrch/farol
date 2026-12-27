import {
  closeSync,
  constants,
  fstatSync,
  lstatSync,
  openSync,
  realpathSync,
} from "node:fs";
import path from "node:path";

const flags = constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW;
const invalid = "UPDATE_CLOSED_DIRECTORIES_INVALID";
const unknown = "UPDATE_CLOSED_RESULT_UNKNOWN";

export function privateDirectoryIdentity(directory) {
  if (
    typeof directory !== "string" ||
    !path.isAbsolute(directory) ||
    path.resolve(directory) !== directory ||
    realpathSync.native(directory) !== directory
  ) {
    throw new Error(invalid);
  }
  const stat = lstatSync(directory, { bigint: true });
  if (
    !stat.isDirectory() ||
    stat.uid !== BigInt(process.geteuid()) ||
    (stat.mode & 0o7777n) !== 0o700n
  ) {
    throw new Error(invalid);
  }
  return stat;
}

function same(left, right) {
  return left.dev === right.dev && left.ino === right.ino;
}

function validate({ directory, original, fd }) {
  const current = privateDirectoryIdentity(directory);
  const opened = fstatSync(fd, { bigint: true });
  if (
    !same(original, current) ||
    !same(original, opened) ||
    opened.uid !== original.uid ||
    opened.mode !== original.mode
  ) {
    throw new Error(invalid);
  }
}

// Go checks all physical path relationships again before using these descriptors.
export async function withClosedDirectories(
  privateDirectory,
  recoveryParent,
  use,
) {
  const held = [];
  let entered = false;
  let lost = false;
  let cleanupFailed = false;
  function check() {
    try {
      if (lost || held.length !== 2) throw new Error(invalid);
      for (const pin of held) validate(pin);
    } catch {
      lost = true;
      throw new Error(entered ? unknown : invalid);
    }
  }

  try {
    try {
      const first = privateDirectoryIdentity(privateDirectory);
      const second = privateDirectoryIdentity(recoveryParent);
      if (
        same(first, second) ||
        privateDirectory.startsWith(recoveryParent + path.sep) ||
        recoveryParent.startsWith(privateDirectory + path.sep) ||
        typeof use !== "function"
      ) {
        throw new Error(invalid);
      }
      const privateFD = openSync(privateDirectory, flags);
      held.push({
        directory: privateDirectory,
        original: first,
        fd: privateFD,
      });
      const recoveryFD = openSync(recoveryParent, flags);
      held.push({
        directory: recoveryParent,
        original: second,
        fd: recoveryFD,
      });
      check();
      entered = true;
      const result = await use(Object.freeze({ privateFD, recoveryFD, check }));
      check();
      return result;
    } finally {
      lost = true;
      for (const { fd } of held.reverse()) {
        try {
          closeSync(fd);
        } catch {
          cleanupFailed = true;
        }
      }
      if (cleanupFailed) throw new Error(unknown);
    }
  } catch {
    throw new Error(entered || cleanupFailed ? unknown : invalid);
  }
}
