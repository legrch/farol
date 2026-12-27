import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { qualifyProfileLaunch } from "../apps/desktop/bridge/profile.ts";
import {
  openExistingNativeProfileStorage,
  recordedComputerId,
} from "../apps/desktop/bridge/storage.ts";
import { promotionUserData } from "./promotion-obligations.mjs";

function refuse() {
  throw new Error("UPDATE_CLOSED_PROFILE_REFUSED");
}

// For the trusted external host only. The caller retains the Desktop directory
// pins until the child exits, including when its outcome is unknown.
export function qualifyClosedProfile() {
  let owner;
  let uncertain = false;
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
        current.profileId !== profileId ||
        current.root !== root ||
        observed.dev !== original.dev ||
        observed.ino !== original.ino
      )
        refuse();
    };
    check();
    let consumed = false;
    let closed = false;
    return Object.freeze({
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
      close() {
        closed = true;
        return owner.close();
      },
    });
  } catch {
    try {
      if (owner && owner.close().state !== "closed") uncertain = true;
    } catch {
      uncertain = true;
    }
    if (uncertain) throw new Error("UPDATE_CLOSED_PROFILE_UNKNOWN");
    refuse();
  }
}
