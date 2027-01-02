import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import type { Writable } from "node:stream";
import { isDeepStrictEqual } from "node:util";
import { BridgeError } from "../errors.ts";
import { parseJSON } from "../channel/frame.ts";
import {
  validate,
  type CoreRetirementAcknowledged,
  type CoreTerminalObservation,
} from "../wire.ts";

// The profile a record is for, as the one-shot's flags name it.
export type ProfileBinding = Readonly<{
  profileId: string;
  root: string;
  device: string;
  inode: string;
}>;

// The binding of the profile an engine opened below its state directory, or none
// where that cannot be seen.
export function profileBinding(
  stateDirectory: string,
  profileId: string,
): ProfileBinding | undefined {
  const root = path.join(stateDirectory, "go-core");
  try {
    const stat = fs.lstatSync(root, { bigint: true });
    if (!stat.isDirectory()) return undefined;
    return Object.freeze({
      profileId,
      root,
      device: String(stat.dev),
      inode: String(stat.ino),
    });
  } catch {
    return undefined;
  }
}

// The one reply is exactly one LF-terminated strict UTF-8 line carrying the
// expected acknowledgement. Anything else throws.
function verifyReply(reply: Buffer, expected: CoreRetirementAcknowledged) {
  if (reply.indexOf(0x0a) !== reply.length - 1 || reply.length === 0)
    throw new BridgeError("unknown", "terminal_record_reply_invalid");
  const value = parseJSON(
    new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(reply),
  );
  if (
    !validate("CoreRetirementAcknowledged", value) ||
    !isDeepStrictEqual(value, expected)
  )
    throw new BridgeError("unknown", "terminal_record_reply_invalid");
}

// Called only with an independently re-attested executable and the retained
// original profile binding. This short Go mode owns durable terminal policy;
// this adapter only owns one child, bounded pipe bytes and exact cleanup.
// The child completes its record only after this host writes the exact reply
// bytes back on descriptor 3; it gets them only for a valid reply from a child
// that has neither failed nor been killed, and otherwise gets none.
export function recordTerminal(
  executable: string,
  profile: ProfileBinding,
  observation: CoreTerminalObservation,
  expected: CoreRetirementAcknowledged,
): Promise<void> {
  if (
    !validate("CoreTerminalObservation", observation) ||
    !validate("CoreRetirementAcknowledged", expected)
  )
    return Promise.reject(
      new BridgeError("refused", "terminal_record_invalid"),
    );
  const payload = JSON.stringify(observation);
  const expectedCopy = structuredClone(expected);
  return new Promise<void>((resolve, reject) => {
    let child: ChildProcessWithoutNullStreams;
    try {
      child = spawn(
        executable,
        [
          "record-native-terminal",
          "--profile",
          profile.profileId,
          "--profile-root",
          profile.root,
          "--profile-device",
          profile.device,
          "--profile-inode",
          profile.inode,
          "--receipt-fd=3",
        ],
        // The fourth stream carries only the confirmation back to the child.
        { stdio: ["pipe", "pipe", "pipe", "pipe"] },
      ) as ChildProcessWithoutNullStreams;
    } catch {
      reject(new BridgeError("unknown", "terminal_record_launch_unconfirmed"));
      return;
    }
    const receipt = child.stdio[3] as Writable | null | undefined;
    if (!child.stdin || !child.stdout || !child.stderr || !receipt) {
      // Nothing was sent or confirmed. End this exact child and what it has.
      child.on("error", () => {});
      for (const stream of child.stdio ?? []) {
        stream?.on("error", () => {});
        stream?.destroy();
      }
      try {
        child.kill("SIGKILL");
      } catch {
        // The outcome is unknown either way.
      }
      reject(new BridgeError("unknown", "terminal_record_pipes_unavailable"));
      return;
    }
    const reply: Buffer[] = [];
    let replyBytes = 0;
    let diagnosticBytes = 0;
    let failed = false;
    let forced = false;
    let settled = false;
    let answered = false;
    let confirmed = false;
    // Ends the confirmation stream once: with the reply, or with nothing.
    const answer = (echo?: Buffer) => {
      if (answered) return;
      answered = true;
      try {
        if (echo) {
          receipt.end(echo);
          confirmed = true;
        } else receipt.end();
      } catch {
        fail();
      }
    };
    const fail = () => {
      failed = true;
      answer();
      if (!forced) {
        forced = true;
        try {
          child.kill("SIGKILL");
        } catch {
          // Only the original close event confirms cleanup.
        }
      }
    };
    const deadline = setTimeout(fail, 3000);
    const cleanupDeadline = setTimeout(() => {
      if (settled) return;
      settled = true;
      clearTimeout(deadline);
      reject(
        new BridgeError("unknown", "terminal_recorder_cleanup_unconfirmed"),
      );
    }, 4000);
    child.stdout.on("data", (data: Buffer) => {
      replyBytes += data.length;
      if (replyBytes > 8192) fail();
      else reply.push(data);
    });
    child.stderr.on("data", (data: Buffer) => {
      diagnosticBytes += data.length;
      if (diagnosticBytes > 8192) fail();
    });
    child.stdin.on("error", fail);
    child.stdout.on("error", fail);
    child.stderr.on("error", fail);
    receipt.on("error", fail);
    child.once("error", fail);
    // The child closes its standard output once the whole reply is written.
    child.stdout.once("end", () => {
      if (failed || forced || settled) return answer();
      const bytes = Buffer.concat(reply);
      try {
        verifyReply(bytes, expectedCopy);
      } catch {
        // No kill: the child reads an empty confirmation and fences itself.
        failed = true;
        return answer();
      }
      answer(bytes);
    });
    child.once("close", (code, signal) => {
      clearTimeout(deadline);
      clearTimeout(cleanupDeadline);
      if (settled) return;
      settled = true;
      if (failed || forced || !confirmed || code !== 0 || signal !== null)
        reject(new BridgeError("unknown", "terminal_record_unconfirmed"));
      else resolve();
    });
    child.stdin.end(payload);
  });
}
