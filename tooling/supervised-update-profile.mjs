import { createHash } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { qualifyProfileLaunch } from "../apps/desktop/bridge/release/profile.ts";
import {
  openExistingNativeProfileStorage,
  recordedComputerId,
} from "../apps/desktop/bridge/release/storage.ts";
import { promotionUserData } from "./promotion-obligations.mjs";

function refuse() {
  throw new Error("UPDATE_CLOSED_PROFILE_REFUSED");
}

function readMarker(fd, name, original) {
  function check(stat) {
    if (
      stat.dev !== original.dev ||
      stat.ino !== original.ino ||
      stat.mode !== original.mode ||
      stat.uid !== original.uid ||
      stat.gid !== original.gid ||
      stat.nlink !== original.nlink ||
      stat.size !== original.size ||
      stat.ctimeNs !== original.ctimeNs ||
      stat.mtimeNs !== original.mtimeNs
    )
      refuse();
  }
  function unchanged() {
    check(fs.fstatSync(fd, { bigint: true }));
    check(fs.lstatSync(name, { bigint: true }));
  }
  unchanged();
  const bytes = Buffer.alloc(4097);
  const count = fs.readSync(fd, bytes, 0, bytes.length, 0);
  unchanged();
  if (BigInt(count) !== original.size) refuse();
  return bytes.subarray(0, count);
}

// For the trusted external host only. The caller retains the Desktop directory
// pins until the child exits, including when its outcome is unknown.
export function qualifyClosedProfile() {
  let owner;
  let marker;
  let closed;
  let uncertain = false;
  function close() {
    if (closed) return closed;
    try {
      closed = owner?.close();
      if (owner && closed?.state !== "closed") uncertain = true;
    } catch {
      uncertain = true;
    }
    if (marker !== undefined) {
      try {
        fs.closeSync(marker);
      } catch {
        uncertain = true;
      }
    }
    if (uncertain)
      closed = Object.freeze({
        state: "unknown",
        code: "PROFILE_CLEANUP_UNKNOWN",
        retry: "never",
      });
    return closed;
  }
  try {
    const uid = process.getuid?.();
    if (
      process.platform !== "darwin" ||
      !Number.isSafeInteger(uid) ||
      uid <= 0 ||
      uid !== process.geteuid?.()
    )
      refuse();
    const { homedir: home, uid: account } = os.userInfo();
    if (account !== uid) refuse();
    const state = path.join(promotionUserData(home), "farol-state");
    const root = path.join(state, "go-core");
    // Cover the interval before the bridge can pin the selected root.
    const original = fs.lstatSync(root, { bigint: true });
    if (!original.isDirectory() || fs.realpathSync(root) !== root) refuse();
    const name = path.join(root, "profile.json");
    const stat = fs.lstatSync(name, { bigint: true });
    if (
      !stat.isFile() ||
      stat.uid !== BigInt(uid) ||
      (stat.mode & 0o7777n) !== 0o600n ||
      stat.nlink !== 1n ||
      stat.size < 1n ||
      stat.size > 4096n
    )
      refuse();
    marker = fs.openSync(
      name,
      fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK,
    );
    const bytes = readMarker(marker, name, stat);
    const markerSha256 = createHash("sha256")
      .update(`farol.profile-marker/1\n${stat.dev}\n${stat.ino}\n`)
      .update(bytes)
      .digest("hex");
    const computer = recordedComputerId(state);
    if (!computer) refuse();
    const { profileId } = openExistingNativeProfileStorage(state, computer);
    const selected = qualifyProfileLaunch({ profileId, root, home });
    uncertain = selected.state === "unknown";
    if (selected.state !== "qualified") refuse();
    owner = selected.profile;
    const check = () => {
      const current = openExistingNativeProfileStorage(state, computer);
      const observed = fs.lstatSync(root, { bigint: true });
      if (
        !bytes.equals(readMarker(marker, name, stat)) ||
        current.profileId !== profileId ||
        current.root !== root ||
        observed.dev !== original.dev ||
        observed.ino !== original.ino
      )
        refuse();
    };
    check();
    let consumed = false;
    return Object.freeze({
      markerSha256,
      beforeSpawn() {
        if (closed || consumed)
          return Object.freeze({
            state: "refused",
            code: closed ? "PROFILE_CLOSED" : "PROFILE_LAUNCH_CONSUMED",
            retry: "never",
          });
        consumed = true;
        try {
          check();
          const result = owner.beforeSpawn();
          if (result.state === "qualified") {
            check();
            const { device, inode } = result.binding;
            if (
              device !== String(original.dev) ||
              inode !== String(original.ino)
            )
              refuse();
          }
          return result;
        } catch {
          return Object.freeze({
            state: "refused",
            code: "PROFILE_CHANGED",
            retry: "never",
          });
        }
      },
      close,
    });
  } catch {
    close();
    if (uncertain) throw new Error("UPDATE_CLOSED_PROFILE_UNKNOWN");
    refuse();
  }
}
