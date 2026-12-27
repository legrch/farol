import { spawn } from "node:child_process";
import path from "node:path";
import { createCoreArtifactVerifier } from "../src/pkg/kernel/infra/artifact.ts";
import { holdClosedAttempt } from "./supervised-update-attempt.mjs";
import { requireClosedUpdateCompatibility } from "./supervised-update-compatibility.mjs";
import { closedUpdateContract as contract } from "./supervised-update-contract.mjs";
import { withClosedDirectories } from "./supervised-update-directories.mjs";
import { readClosedUpdateResult } from "./supervised-update-go-core.mjs";
import { qualifyClosedProfile } from "./supervised-update-profile.mjs";
import { captureClosedUpdateResources } from "./supervised-update-resources.mjs";

const refused = "UPDATE_CLOSED_LAUNCH_REFUSED";
const unknown = "UPDATE_CLOSED_RESULT_UNKNOWN";
const budget = 605_000; // Go's original 600 s entry budget plus process teardown.
const verification = createCoreArtifactVerifier({
  refuse() {
    throw new Error(refused);
  },
  isRefusal: (error) => error?.message === refused,
});

// Keep all borrowed inputs through the original close, even on a broken
// request pipe, excess output or deadline. No output reopens this attempt.
async function exchange(
  executable,
  binding,
  loan,
  directories,
  expected,
  recoveryId,
  expire,
) {
  const end = performance.now() + budget;
  const child = spawn(
    executable,
    [
      contract.command,
      "--profile",
      binding.profileId,
      "--profile-root",
      binding.root,
      "--profile-device",
      binding.device,
      "--profile-inode",
      binding.inode,
      "--expected-build",
      expected.buildId,
    ],
    {
      cwd: "/",
      env: { LANG: "C.UTF-8", PATH: "/usr/bin:/bin" },
      stdio: [
        "ignore",
        "pipe",
        "ignore",
        "pipe",
        loan.applicationFD,
        loan.metadataFD,
        directories.privateFD,
        directories.recoveryFD,
      ],
    },
  );
  // Descriptor exhaustion may leave a ChildProcess without stdio. Its
  // asynchronous error and close still belong to this exact attempt.
  let failed = false;
  const fail = () => {
    failed = true;
  };
  child.on("error", fail);
  const closed = new Promise((resolve) => {
    child.once("close", (code, signal) => resolve({ code, signal }));
  });
  const reply = Buffer.alloc(contract.resultLimit);
  const request = child.stdio?.[3];
  let length = 0;
  let sent = false;
  let exited = false;
  child.once("exit", (code, signal) => {
    exited = true;
    if (code !== 0 || signal !== null) fail();
  });
  child.stdout?.on("error", fail);
  child.stdout?.on("data", (chunk) => {
    if (!Buffer.isBuffer(chunk) || length + chunk.length > reply.length) {
      fail();
    } else if (!failed) {
      length += chunk.copy(reply, length);
    }
  });
  request?.on("error", fail);
  child.once("spawn", () => {
    try {
      if (failed || !child.stdout || !request || performance.now() >= end)
        throw new Error(unknown);
      request.end(loan.frame, (error) => {
        if (error) fail();
        else sent = true;
      });
    } catch {
      fail();
      request?.destroy();
    }
  });
  const deadline = setTimeout(
    () => {
      // Only the answer is over. The original process still joins its helper
      // and holds the claims for it, so it is never asked to end: its close
      // alone releases the borrowed handles.
      fail();
      expire();
    },
    Math.max(0, end - performance.now()),
  );
  const { code, signal } = await closed;
  clearTimeout(deadline);
  if (failed || !exited || !sent || performance.now() >= end)
    throw new Error(unknown);
  return readClosedUpdateResult(
    child.stdout,
    reply.subarray(0, length),
    code,
    signal,
    expected,
    recoveryId,
  );
}

// Internal to the trusted, bundled supervisor. The input selects an already
// approved TARGET package. Never take a command, binary or profile from it.
// The caller privately retains this attempt's backup locator before launch.
// It is not proof of capture, permission to restore or a public result field.
export async function prepareClosedUpdate(selection) {
  let resources, approved;
  try {
    resources = await captureClosedUpdateResources(selection);
    // This precedes any profile access or future request to quit. Never probe
    // a candidate by executing it to discover its supported commands.
    approved = requireClosedUpdateCompatibility(resources);
  } catch {
    throw new Error(refused);
  }
  let spent = false;
  // Custody is either an existing external recorder or an independently
  // retained file and digest. No field in the update request selects it.
  return function run(request, custody) {
    if (spent) throw new Error("UPDATE_CLOSED_LAUNCH_SPENT");
    spent = true;
    // The deadline resolves only the public outcome. The caller must retain
    // external custody until settled, even if the original process outlives
    // that outcome. Settled is not success or a second result channel.
    const report = Promise.withResolvers();
    let saved = null;
    let expired = false;
    const retain = (root) => {
      // The location may hold a partial copy, a complete copy or nothing.
      // Neither a directory nor a receipt can confirm this installation.
      saved = Object.freeze({ status: "unconfirmed", root });
      return typeof custody === "function" ? custody(root) : true;
    };
    const settled = attempt(request, custody, retain, () => {
      expired = true;
      report.reject(new Error(unknown));
    })
      .then((reply) => {
        if (expired || !saved) throw new Error(unknown);
        // Only a fully unwound launch can confirm this private observation.
        // Leave the profile digest and backup location out of public results.
        const { schema, status, operationId, buildId, artifactSha256 } = reply;
        saved = Object.freeze({
          status: "verified",
          root: saved.root,
          operationId,
          profileDigest: reply.profileDigest,
        });
        return Object.freeze({
          schema,
          status,
          operationId,
          buildId,
          artifactSha256,
        });
      })
      .then(report.resolve, report.reject);
    return Object.freeze({
      result: report.promise,
      settled,
      recovery: () => saved,
    });
  };

  async function attempt(request, input, remember, expire) {
    if (typeof input === "function") return own(request, remember, expire);
    let held;
    try {
      held = holdClosedAttempt(input);
    } catch {
      throw new Error(refused);
    }
    try {
      const result = await own(request, remember, expire, held);
      try {
        held.check();
      } catch {
        throw new Error(unknown);
      }
      return result;
    } finally {
      try {
        held.close();
      } catch {
        throw new Error(unknown);
      }
    }
  }

  async function own(request, remember, expire, held) {
    // Capture the original marker independently of the caller's request.
    // Keep the inode pinned across serialization, child use and cleanup.
    let profile;
    try {
      profile = qualifyClosedProfile();
    } catch (error) {
      throw new Error(
        error?.message === "UPDATE_CLOSED_PROFILE_REFUSED" ? refused : unknown,
      );
    }
    try {
      return await lend(request, profile, remember, expire, held);
    } finally {
      let released;
      try {
        released = profile.close();
      } catch {
        throw new Error(unknown);
      }
      if (released?.state !== "closed") throw new Error(unknown);
    }
  }

  async function lend(request, profile, remember, expire, held) {
    let borrowed = false;
    let result;
    try {
      result = await resources.withClosedUpdate(
        request,
        profile.markerSha256,
        async (loan) => {
          borrowed = true;
          // Consume only the frozen serializer output, never the caller's
          // mutable paths, expected identity or manifest after an await.
          const frame = JSON.parse(loan.frame);
          const {
            selection: selected,
            privateDirectory,
            recoveryParent,
            recoveryId,
            profileMarkerSha256,
          } = frame;
          const { expected } = selected;
          const artifact = loan.goCoreArtifact;
          const measure = () =>
            verification.verifyCoreExecutable(artifact, {
              artifactRoot: path.join(resources.app, "Contents/Resources/app"),
              build: artifact.build,
              binary: artifact.binary,
            });
          return withClosedDirectories(
            privateDirectory,
            recoveryParent,
            async (directories) => {
              let executable;
              try {
                held?.before(frame);
                if (
                  profile.markerSha256 !== profileMarkerSha256 ||
                  expected.buildId !== approved.buildId ||
                  expected.artifactSha256 !== approved.artifactSha256 ||
                  artifact.binary.sha256 !== approved.binarySha256 ||
                  loan.goCoreBuild.buildId !== expected.buildId ||
                  artifact.build.buildId !== expected.buildId ||
                  artifact.binary.path !== "farol-backend" ||
                  typeof recoveryId !== "string" ||
                  !/^[0-9a-f]{32}$/u.test(recoveryId) ||
                  loan.recoveryRoot !==
                    path.join(
                      recoveryParent,
                      "farol-closed-pair-" + recoveryId,
                    ) ||
                  (await remember(loan.recoveryRoot)) !== true ||
                  (await resources.verify()) !== true
                )
                  return null;
                executable = measure();
                directories.check();
              } catch {
                return null;
              }
              const current = profile.beforeSpawn();
              if (current.state === "unknown") throw new Error(unknown);
              if (current.state !== "qualified") return null;
              try {
                held?.before(frame);
              } catch {
                return null;
              }
              const result = await exchange(
                executable,
                current.binding,
                loan,
                directories,
                expected,
                recoveryId,
                expire,
              );
              if (measure() !== executable) throw new Error(unknown);
              return result;
            },
          ).catch((error) => {
            if (error?.message === "UPDATE_CLOSED_DIRECTORIES_INVALID")
              return null;
            throw error;
          });
        },
        held?.recoveryId,
      );
    } catch {
      // After borrowing begins, only a fully unwound, known refusal (null)
      // can report that no launch took place. Never downgrade loss of custody.
      throw new Error(borrowed ? unknown : refused);
    }
    if (result === null) throw new Error(refused);
    return result;
  }
}
