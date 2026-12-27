import { describe, expect, it, vi } from "vitest";
import {
  composition,
  entry,
  everyStep,
} from "../../../tests/support/composition";
import {
  DESKTOP_LAUNCH_RESULT_PREFIX,
  DESKTOP_STARTUP_FAILURE_PREFIX,
  desktopStartupFailureCode,
  desktopStartupFailureNotice,
  runDesktopStartupBoundary,
  startupNoticeAllowed,
  terminateDesktopStartup,
  windowFailureReporter,
} from "./reason";
import { StartAbandoned } from "../bridge/abandon";
import { BridgeError } from "../bridge/client";

describe("an app reopened by an update", () => {
  it("says why it did not open instead of vanishing", () => {
    const notify = vi.fn();
    terminateDesktopStartup(new Error("UPDATE_RELAUNCH_TIMEOUT"), "preview", {
      write: vi.fn(),
      exit: vi.fn(),
      notify,
    });
    expect(notify).toHaveBeenCalledExactlyOnceWith(
      "Farol did not open after the update",
      "Farol could not finish checking the update in time, so it did not start. Your folders were not changed. Open Farol again in a few minutes.\n\nCode: UPDATE_RELAUNCH_TIMEOUT",
    );
  });
});

describe("startup notice interactivity", () => {
  it("allows the modal notice only for an interactive launch", () => {
    expect(startupNoticeAllowed({}, [])).toBe(true);
    expect(startupNoticeAllowed({ CI: "false" }, [])).toBe(true);
    expect(startupNoticeAllowed({ FAROL_E2E: "1" }, [])).toBe(false);
    expect(startupNoticeAllowed({ FAROL_NONINTERACTIVE: "1" }, [])).toBe(false);
    expect(startupNoticeAllowed({ CI: "true" }, [])).toBe(false);
    expect(startupNoticeAllowed({ CI: "1" }, [])).toBe(false);
  });

  // The packaged launchers rebuild the environment, so the arguments say it too.
  it.each(["--owner-background-only", "--preview-window-mode=hidden"])(
    "keeps the box away from a launch with %s",
    (argument) => {
      expect(startupNoticeAllowed({}, ["Farol", argument])).toBe(false);
    },
  );
});

describe("desktop startup failure boundary", () => {
  it("preserves an unsafe Preview profile without suggesting a rebuild or retry", () => {
    const write = vi.fn<(message: string) => void>();
    const exit = vi.fn<(code: number) => void>();
    terminateDesktopStartup(
      new Error("OWNER_PREVIEW_PROFILE_DIRECTORY_UNSAFE"),
      "owner-preview",
      { write, exit },
    );
    expect(write.mock.calls[0]?.[0]).toContain(
      "Preserve the existing directories",
    );
    expect(write.mock.calls[0]?.[0]).not.toContain(
      "Rebuild the exact candidate",
    );
    expect(exit).toHaveBeenCalledExactlyOnceWith(1);
  });

  it.each(["dev", "preview"] as const)(
    "classifies an unconfirmed previous shutdown in %s as profile recovery",
    (environment) => {
      for (const failure of [
        new Error("DESKTOP_PREVIOUS_QUIT_UNCONFIRMED"),
        new BridgeError("refused", "previous_host_drain_unconfirmed"),
      ]) {
        const write = vi.fn<(message: string) => void>();
        const exit = vi.fn<(code: number) => void>();
        terminateDesktopStartup(failure, environment, { write, exit });
        const report = write.mock.calls[0]?.[0];
        expect(report).toContain("previous session did not confirm shutdown");
        expect(report).toContain("Preserve the existing profile");
        expect(report).toContain(
          "rebuilding the app does not settle this state",
        );
        expect(report).not.toContain("Rebuild the exact candidate");
        expect(report).not.toContain("run 'task dev' again");
        expect(report).toContain(
          `${DESKTOP_STARTUP_FAILURE_PREFIX}${desktopStartupFailureCode(failure)}`,
        );
        expect(report).toContain(
          `${DESKTOP_LAUNCH_RESULT_PREFIX}startup-failed`,
        );
        expect(write).toHaveBeenCalledOnce();
        expect(exit).toHaveBeenCalledExactlyOnceWith(1);
      }
    },
  );

  it("reports a failed Go boundary exactly once without retrying its effect", async () => {
    const effect = vi.fn(async () => {
      throw new BridgeError("refused", "invalid_computer_publication");
    });
    const failure = await runDesktopStartupBoundary("go-core", effect).catch(
      (error: unknown) => error,
    );
    const write = vi.fn<(message: string) => void>();
    const exit = vi.fn<(code: number) => void>();
    terminateDesktopStartup(failure, "dev", { write, exit });
    expect(effect).toHaveBeenCalledOnce();
    expect(write.mock.calls[0]?.[0]).toContain(
      "FAROL_STARTUP_FAILURE_STAGE:go-core",
    );
    expect(write.mock.calls[0]?.[0]).toContain(
      `${DESKTOP_STARTUP_FAILURE_PREFIX}GO_CORE_INVALID_COMPUTER_PUBLICATION`,
    );
    expect(exit).toHaveBeenCalledExactlyOnceWith(1);
  });

  it.each(["dev", "preview"] as const)(
    "does not suggest restarting an unknown startup in %s, including known bridge codes",
    async (environment) => {
      for (const code of ["transport_ended", "backend_unavailable"]) {
        const action = vi.fn(() => {
          throw new BridgeError("unknown", code);
        });
        const failure = await runDesktopStartupBoundary(
          "go-core",
          action,
        ).catch((error: unknown) => error);
        const write = vi.fn<(message: string) => void>();
        terminateDesktopStartup(failure, environment, {
          write,
          exit: () => undefined,
        });
        const report = write.mock.calls[0]?.[0];
        expect(report).toContain("startup outcome is unconfirmed");
        expect(report).toContain("Do not repeat an unconfirmed operation");
        expect(report).not.toContain("run 'task dev' again");
        expect(report).not.toContain("Rebuild the exact candidate");
        expect(action).toHaveBeenCalledOnce();
      }
    },
  );

  it.each(["unknown", "refused", "unavailable", "unsupported"] as const)(
    "retains %s classification while redacting arbitrary bridge codes",
    async (state) => {
      const privateCode = "private_payload_that_looks_like_a_code";
      const failure = await runDesktopStartupBoundary("go-settings", () => {
        throw new BridgeError(state, privateCode);
      }).catch((error: unknown) => error);
      const write = vi.fn<(message: string) => void>();
      terminateDesktopStartup(failure, "dev", { write, exit: () => undefined });
      expect(write.mock.calls[0]?.[0]).toContain(
        `GO_CORE_${state.toUpperCase()}`,
      );
      expect(write.mock.calls[0]?.[0]).not.toContain(privateCode);
    },
  );

  it("reports the local failure phase without copying native exception text", async () => {
    const failure = await runDesktopStartupBoundary("main-window", () => {
      throw new Error("private /Users/owner/state path");
    }).catch((error: unknown) => error);
    const write = vi.fn<(message: string) => void>();
    terminateDesktopStartup(failure, "dev", { write, exit: () => undefined });
    expect(write.mock.calls[0]?.[0]).toContain(
      "FAROL_STARTUP_FAILURE_STAGE:main-window",
    );
    expect(write.mock.calls[0]?.[0]).toContain("DESKTOP_STARTUP_FAILED");
    expect(write.mock.calls[0]?.[0]).not.toContain("/Users/");
  });

  it.each(["private_payload_that_looks_like_a_code", null, 42])(
    "redacts malformed bridge state without losing the failure phase (%s)",
    async (state) => {
      const failure = await runDesktopStartupBoundary("go-core", () => {
        throw new BridgeError(state as "unknown", "unlisted_private_code");
      }).catch((error: unknown) => error);
      const write = vi.fn<(message: string) => void>();
      terminateDesktopStartup(failure, "dev", { write, exit: () => undefined });
      expect(write.mock.calls[0]?.[0]).toContain("GO_CORE_FAILURE");
      expect(write.mock.calls[0]?.[0]).toContain(
        "FAROL_STARTUP_FAILURE_STAGE:go-core",
      );
      expect(write.mock.calls[0]?.[0]).not.toContain("PRIVATE_PAYLOAD");
      expect(write.mock.calls[0]?.[0]).not.toContain("unlisted_private_code");
    },
  );

  it("returns successful startup values without introducing another call", async () => {
    const value = { ready: true };
    const effect = vi.fn(() => value);
    expect(await runDesktopStartupBoundary("configuration", effect)).toBe(
      value,
    );
    expect(effect).toHaveBeenCalledOnce();
  });

  it("rejects an unknown phase before invoking the startup action", async () => {
    const effect = vi.fn();
    await expect(
      runDesktopStartupBoundary("private-phase" as "go-core", effect),
    ).rejects.toThrow("DESKTOP_STARTUP_PHASE_INVALID");
    expect(effect).not.toHaveBeenCalled();
  });
  it("reports a bounded DEV failure and terminates nonzero", () => {
    const write = vi.fn<(message: string) => void>();
    const exit = vi.fn<(code: number) => void>();

    terminateDesktopStartup(
      new Error("INSTANCE_BUILD_IDENTITY_INVALID"),
      "dev",
      { write, exit },
    );

    expect(write).toHaveBeenCalledOnce();
    expect(write.mock.calls[0]?.[0]).toContain(
      "Farol Dev main-process startup failed",
    );
    expect(write.mock.calls[0]?.[0]).toContain(
      `${DESKTOP_STARTUP_FAILURE_PREFIX}INSTANCE_BUILD_IDENTITY_INVALID`,
    );
    expect(write.mock.calls[0]?.[0]).toContain(
      `${DESKTOP_LAUNCH_RESULT_PREFIX}startup-failed`,
    );
    expect(exit).toHaveBeenCalledExactlyOnceWith(1);
  });

  it("reports distinct Dev profiles without moving or merging them", () => {
    const write = vi.fn<(message: string) => void>();
    const exit = vi.fn<(code: number) => void>();
    terminateDesktopStartup(
      new Error("DEV_PROFILE_DIRECTORY_AMBIGUOUS"),
      "dev",
      {
        write,
        exit,
      },
    );
    expect(write.mock.calls[0]?.[0]).toContain(
      "Two distinct Dev profiles exist",
    );
    expect(write.mock.calls[0]?.[0]).toContain("neither was moved or merged");
    expect(exit).toHaveBeenCalledExactlyOnceWith(1);
  });

  for (const environment of ["dev", "preview"] as const) {
    for (const code of [
      "BUILT_IN_DISPLAY_UNAVAILABLE",
      "SECONDARY_DISPLAY_UNAVAILABLE",
      "WINDOW_DISPLAY_UNAVAILABLE",
      "WINDOW_PRIMARY_DISPLAY_MISSING",
      "WINDOW_DISPLAY_GEOMETRY_INVALID",
      "VISIBLE_TEST_VIEWPORT_UNAVAILABLE",
    ]) {
      it(`classifies ${code} in ${environment} without suggesting a rebuild`, () => {
        const write = vi.fn<(message: string) => void>();
        const exit = vi.fn<(code: number) => void>();
        terminateDesktopStartup(new Error(code), environment, { write, exit });
        const report = write.mock.calls[0]?.[0];
        expect(report).toContain("display");
        expect(report).not.toContain("Rebuild");
        expect(report).not.toContain("local build or configuration issue");
        expect(report).toContain(`${DESKTOP_STARTUP_FAILURE_PREFIX}${code}`);
        expect(report).toContain(
          `${DESKTOP_LAUNCH_RESULT_PREFIX}startup-failed`,
        );
        expect(exit).toHaveBeenCalledExactlyOnceWith(1);
      });
    }
  }

  // A packaged launch on a busy Mac refused with a bare GO_CORE_REFUSED and a
  // rebuild remedy; a spent qualification budget must name itself instead.
  it.each([
    ["core_resources_deadline_expired", true],
    ["shell_runtime_deadline_expired", true],
    ["core_resources_unqualified", false],
    ["shell_runtime_unqualified", false],
  ] as const)(
    "names Go-core qualification refusal %s",
    async (bridgeCode, spentBudget) => {
      const failure = await runDesktopStartupBoundary("go-core", () => {
        throw new BridgeError("refused", bridgeCode);
      }).catch((error: unknown) => error);
      const write = vi.fn<(message: string) => void>();
      const exit = vi.fn<(code: number) => void>();
      terminateDesktopStartup(failure, "preview", { write, exit });
      const report = write.mock.calls[0]?.[0];
      expect(report).toContain(
        `${DESKTOP_STARTUP_FAILURE_PREFIX}GO_CORE_${bridgeCode.toUpperCase()}`,
      );
      expect(report).not.toContain("GO_CORE_REFUSED");
      if (spentBudget) {
        expect(report).toContain("Preserve the profile and startup records");
        expect(report).toContain(
          "previous shutdown state before another launch",
        );
        expect(report).not.toContain("Open the app again");
        expect(report).not.toContain("Rebuild");
      } else {
        expect(report).toContain("Rebuild the exact candidate");
      }
      expect(exit).toHaveBeenCalledExactlyOnceWith(1);
    },
  );

  it("retains the exact-candidate remedy for an unrelated build identity failure", () => {
    const write = vi.fn<(message: string) => void>();
    terminateDesktopStartup(
      new Error("INSTANCE_BUILD_IDENTITY_INVALID"),
      "preview",
      {
        write,
        exit: () => undefined,
      },
    );
    expect(write.mock.calls[0]?.[0]).toContain("Rebuild the exact candidate");
    expect(write.mock.calls[0]?.[0]).not.toContain("visible-test display");
  });

  it("does not copy an arbitrary exception or private path into the report", () => {
    const privateMessage =
      "failed while reading /Users/owner/private/auth-state.json";
    expect(desktopStartupFailureCode(new Error(privateMessage))).toBe(
      "DESKTOP_STARTUP_FAILED",
    );
    const write = vi.fn<(message: string) => void>();
    terminateDesktopStartup(new Error(privateMessage), "preview", {
      write,
      exit: () => undefined,
    });
    expect(write.mock.calls[0]?.[0]).not.toContain(privateMessage);
    expect(write.mock.calls[0]?.[0]).not.toContain("/Users/");
  });

  it("names a start that Quit gave up and that did not end cleanly", async () => {
    const failure = await runDesktopStartupBoundary("go-core", () => {
      throw new StartAbandoned(false);
    }).catch((error: unknown) => error);
    expect(desktopStartupFailureCode(failure)).toBe(
      "GO_CORE_STARTUP_CLEANUP_UNCONFIRMED",
    );
  });

  it("reports a profile from a newer build by its own code, not a generic refusal", () => {
    const error = new BridgeError("refused", "FAROL_PROFILE_NEWER_THAN_BUILD");
    expect(desktopStartupFailureCode(error)).toBe(
      "FAROL_PROFILE_NEWER_THAN_BUILD",
    );
    const write = vi.fn<(message: string) => void>();
    terminateDesktopStartup(error, "preview", {
      write,
      exit: () => undefined,
    });
    expect(write.mock.calls[0]?.[0]).toContain(
      "FAROL_STARTUP_FAILURE:FAROL_PROFILE_NEWER_THAN_BUILD",
    );
    expect(write.mock.calls[0]?.[0]).toContain("newer version of Farol");
  });

  it("probes the profile schema before the instance lock, stage marker and any admission", () => {
    // Order is the contract. The entry cannot be started in a unit test, so
    // this reads the real source: the probe runs while the host is composed,
    // before the first userData writer, and nothing stores its result.
    const at = (source: string, text: string) => {
      const index = source.indexOf(text);
      expect(index, text).toBeGreaterThan(0);
      return index;
    };
    const shell = composition("shell");
    expect(at(shell, "refuseProfileNewerThanBuild(statePaths()")).toBeLessThan(
      at(shell, "createStartupStage("),
    );
    expect(composition("host")).toContain(
      "const shell: ShellStep = composeShell(",
    );
    const main = entry();
    expect(at(main, "composeDesktopHost({")).toBeLessThan(
      at(main, "requestSingleInstanceLock("),
    );
    // The Quit trace and the startup owner are built by the run alone.
    const startup = composition("startup");
    at(startup, "traceStartupQuit({");
    at(startup, "createStartup(");
    at(startup, "startup.admit");
    const host = composition("host");
    expect(at(host, "composeShell(base,")).toBeLessThan(
      at(host, "startDesktop("),
    );
    // A top-level throw is reported by desktop-entry's handled import.
    expect(shell).not.toMatch(/\btry\b/);
    expect(everyStep()).not.toContain("profileRefusal");
  });

  describe("first-launch adoption failures reach the user", () => {
    const notices = [
      [
        "FAROL_PROFILE_NEWER_THAN_BUILD",
        "The saved Farol data was written by a newer version of Farol than this one. Open it with that newer version. This version did not change the data.",
      ],
      [
        "UPDATE_INSTALLER_CUSTODY_UNCONFIRMED",
        "Farol cannot confirm that its installation finished, so it did not start. Nothing was changed. If an installation is still running, let it finish and open Farol again: Farol reads the result each time it opens. Otherwise move the folder io.github.legrch.farol-installer out of ~/Library/Application Support, keeping it, and open Farol again: Farol then checks this copy against the published releases before it starts.",
      ],
      [
        "UPDATE_ADOPTION_NETWORK_FAILURE",
        "Farol could not verify this copy on its first launch, so it did not start. Nothing was changed. Connect to the internet, then open Farol again.",
      ],
      [
        "UPDATE_ADOPTION_RATE_LIMITED",
        "GitHub is limiting requests from this network, so Farol could not check this copy and did not start. Nothing was changed. Wait up to an hour, then open Farol again.",
      ],
      [
        "UPDATE_ADOPTION_RELEASE_WITHDRAWN",
        "GitHub no longer has this version's release file, so Farol could not check this copy and did not start. Nothing was changed. Download Farol from its releases page.",
      ],
      [
        "UPDATE_ADOPTION_RELEASE_NOT_FOUND",
        "This copy of Farol isn't a published release. Nothing was changed. Download Farol from its releases page.",
      ],
      [
        "UPDATE_ADOPTION_TREE_MISMATCH",
        "This copy of Farol doesn't match its published release. Nothing was changed. Download it again.",
      ],
      [
        "UPDATE_ADOPTION_RELEASE_MISMATCH",
        "This copy of Farol doesn't match its published release. Nothing was changed. Download it again.",
      ],
    ] as const;

    it.each(notices)(
      "maps %s to its notice and remedy and notifies once",
      (code, message) => {
        const shown = `${message}\n\nCode: ${code}`;
        expect(desktopStartupFailureNotice(code)?.message).toBe(shown);
        const write = vi.fn<(message: string) => void>();
        const exit = vi.fn<(code: number) => void>();
        const notify = vi.fn<(title: string, message: string) => void>();
        terminateDesktopStartup(new Error(code), "preview", {
          write,
          exit,
          notify,
        });
        const report = write.mock.calls[0]?.[0];
        expect(report).toContain(message);
        expect(report).not.toContain("Rebuild the exact candidate");
        expect(report).toContain(`${DESKTOP_STARTUP_FAILURE_PREFIX}${code}`);
        expect(notify).toHaveBeenCalledExactlyOnceWith(
          expect.any(String),
          shown,
        );
        expect(notify.mock.calls[0]![0].length).toBeGreaterThan(0);
        expect(exit).toHaveBeenCalledExactlyOnceWith(1);
      },
    );

    it("names the time GitHub's limit ends when it is known", () => {
      const retryAt = Date.UTC(2026, 11, 24, 12, 30, 20);
      const next = new Date(retryAt + 40_000).toLocaleTimeString([], {
        hour: "2-digit",
        minute: "2-digit",
      });
      const write = vi.fn<(message: string) => void>();
      const notify = vi.fn<(title: string, message: string) => void>();
      terminateDesktopStartup(
        Object.assign(new Error("UPDATE_ADOPTION_RATE_LIMITED"), { retryAt }),
        "preview",
        { write, exit: vi.fn(), notify },
      );
      const message = `GitHub is limiting requests from this network, so Farol could not check this copy and did not start. Nothing was changed. Open Farol again after ${next}.`;
      expect(notify).toHaveBeenCalledExactlyOnceWith(
        expect.any(String),
        `${message}\n\nCode: UPDATE_ADOPTION_RATE_LIMITED`,
      );
      expect(write.mock.calls[0]?.[0]).toContain(message);
    });

    it("says something for every other code and keeps the developer remedy on stderr", () => {
      for (const failure of [
        new Error("UPDATE_ACCEPTED_SOURCE_UNCONFIRMED"),
        new Error("UPDATE_ADOPTION_RECORD_UNWRITTEN"),
        new Error("private /Users/owner/path"),
        new Error("GO_CORE_STARTUP_CLEANUP_UNCONFIRMED"),
      ]) {
        const write = vi.fn<(message: string) => void>();
        const exit = vi.fn<(code: number) => void>();
        const notify = vi.fn<(title: string, message: string) => void>();
        terminateDesktopStartup(failure, "preview", { write, exit, notify });
        expect(notify).toHaveBeenCalledExactlyOnceWith(
          "Farol could not start",
          `Something went wrong while Farol was starting, so it closed. Your folders were not changed. Open Farol again. If this happens again, report the code below.\n\nCode: ${desktopStartupFailureCode(failure)}`,
        );
        expect(write.mock.calls[0]?.[0]).toContain(
          "Rebuild the exact candidate",
        );
        expect(exit).toHaveBeenCalledExactlyOnceWith(1);
      }
    });

    // Updates need the engine too, so this box is the only way past a version
    // whose engine never starts.
    it("names the releases page where the engine refused to start", () => {
      const failure = new BridgeError(
        "refused",
        "invalid_computer_publication",
      );
      const notify = vi.fn<(title: string, message: string) => void>();
      terminateDesktopStartup(failure, "preview", {
        write: () => undefined,
        exit: () => undefined,
        notify,
      });
      expect(notify).toHaveBeenCalledExactlyOnceWith(
        "Farol could not start",
        "Farol's engine did not start, so Farol closed. Your folders were not changed. Open Farol again. If this happens again, download Farol from its releases page and report the code below.\n\nCode: GO_CORE_INVALID_COMPUTER_PUBLICATION",
      );
    });

    it("names no other copy where an earlier engine may still run", () => {
      for (const code of [
        "GO_CORE_STARTUP_CLEANUP_UNCONFIRMED",
        "GO_CORE_PREVIOUS_HOST_DRAIN_UNCONFIRMED",
      ])
        expect(desktopStartupFailureNotice(code)?.message).not.toMatch(
          /releases page/u,
        );
    });

    it("says that it could not tell how an unconfirmed start ended", async () => {
      const failure = await runDesktopStartupBoundary("go-core", () => {
        throw new BridgeError("unknown", "transport_ended");
      }).catch((error: unknown) => error);
      const notify = vi.fn<(title: string, message: string) => void>();
      terminateDesktopStartup(failure, "preview", {
        write: () => undefined,
        exit: () => undefined,
        notify,
      });
      expect(notify).toHaveBeenCalledExactlyOnceWith(
        "Farol could not confirm its start",
        "Farol could not tell how its start ended, so it closed. Your folders were not changed. Keep Farol's saved data and open Farol again. If this happens again, report the code below.\n\nCode: GO_CORE_UNKNOWN",
      );
    });

    // A box would keep this process open while the helper opens the new
    // version, which it does only once.
    it.each(["STARTUP_PROMOTION_BUSY", "UPDATE_HELPER_EXIT_UNCONFIRMED"])(
      "leaves a launch beside an update at once: %s",
      (code) => {
        const notify = vi.fn();
        terminateDesktopStartup(new Error(code), "preview", {
          write: () => undefined,
          exit: () => undefined,
          notify,
        });
        expect(notify).not.toHaveBeenCalled();
      },
    );

    it("exits with code 1 and still reports when the notice throws", () => {
      const write = vi.fn<(message: string) => void>();
      const exit = vi.fn<(code: number) => void>();
      const notify = vi.fn(() => {
        throw new Error("dialog unavailable");
      });
      expect(() =>
        terminateDesktopStartup(
          new Error("UPDATE_ADOPTION_NETWORK_FAILURE"),
          "preview",
          { write, exit, notify },
        ),
      ).not.toThrow();
      expect(write).toHaveBeenCalledOnce();
      expect(notify).toHaveBeenCalledOnce();
      expect(exit).toHaveBeenCalledExactlyOnceWith(1);
    });

    it("works without a notify hook", () => {
      const exit = vi.fn<(code: number) => void>();
      terminateDesktopStartup(
        new Error("UPDATE_ADOPTION_NETWORK_FAILURE"),
        "preview",
        { write: () => undefined, exit },
      );
      expect(exit).toHaveBeenCalledExactlyOnceWith(1);
    });
  });
});

describe("a start that could not write to the disk", () => {
  const failure = (code: string) =>
    Object.assign(new Error(`${code}: write failed, open '/private/x'`), {
      code,
    });
  const shown = async (error: unknown) => {
    const notify = vi.fn();
    terminateDesktopStartup(error, "preview", {
      write: vi.fn(),
      exit: vi.fn(),
      notify,
    });
    expect(notify).toHaveBeenCalledTimes(1);
    return notify.mock.calls[0] as [string, string];
  };

  it.each([
    [
      "ENOSPC",
      "Your disk is full",
      "Farol could not write to your disk because it is full, so it did not start. Free up some space, then open Farol again.\n\nCode: DESKTOP_DISK_FULL",
    ],
    [
      "EDQUOT",
      "Your disk is full",
      "Farol could not write to your disk because it is full, so it did not start. Free up some space, then open Farol again.\n\nCode: DESKTOP_DISK_FULL",
    ],
    [
      "EROFS",
      "Your disk is read-only",
      "Farol could not write to your disk because it is read-only, so it did not start. Restart your Mac, then open Farol again.\n\nCode: DESKTOP_DISK_READ_ONLY",
    ],
  ])("says what is wrong after %s", async (code, title, message) => {
    expect(await shown(failure(code))).toEqual([title, message]);
    // The same where the engine could not write and answered the errno name.
    expect(await shown(new BridgeError("refused", code))).toEqual([
      title,
      message,
    ]);
    const bounded = await runDesktopStartupBoundary("configuration", () => {
      throw failure(code);
    }).catch((error: unknown) => error);
    expect(await shown(bounded)).toEqual([title, message]);
  });

  it.each([new Error("/private/x"), new Error(""), "not an error", undefined])(
    "has a sentence for a failure it cannot name (%s)",
    async (error) => {
      const [title, message] = await shown(error);
      expect(title).toBe("Farol could not start");
      expect(message).toMatch(
        /^[A-Z][\s\S]+\.\n\nCode: DESKTOP_STARTUP_FAILED$/u,
      );
    },
  );
});

describe("a window that could not open after startup", () => {
  function reporter(
    env: NodeJS.ProcessEnv = {},
    argv: string[] = [],
    state: Partial<{
      succeeded: boolean;
      quitInProgress: boolean;
      installedUpdateAdmission: boolean;
    }> = {},
  ) {
    let dismiss!: () => void;
    const show = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          dismiss = resolve;
        }),
    );
    const write = vi.fn();
    const report = windowFailureReporter({
      env,
      argv,
      stderr: { write },
      dialog: { showMessageBox: show as never },
      startup: { succeeded: state.succeeded ?? true },
      admission: {
        quitInProgress: state.quitInProgress ?? false,
        installedUpdateAdmission: state.installedUpdateAdmission ?? false,
      },
    });
    return { report, show, write, dismiss: () => dismiss() };
  }

  it.each([
    [
      new Error("WINDOW_DISPLAY_UNAVAILABLE"),
      "Farol is still running. Quit it, then open it again.\n\nCode: WINDOW_DISPLAY_UNAVAILABLE",
    ],
    [
      new Error("/private/x"),
      "Farol is still running. Quit it, then open it again.\n\nCode: WINDOW_OPEN_FAILED",
    ],
    [
      Object.assign(new Error("full"), { code: "ENOSPC" }),
      "Your disk is full. Free up some space, then open the window again.\n\nCode: DESKTOP_DISK_FULL",
    ],
    [
      Object.assign(new Error("readonly"), { code: "EROFS" }),
      "Your disk is read-only. Restart your Mac, then open Farol again.\n\nCode: DESKTOP_DISK_READ_ONLY",
    ],
  ])("says the reason (%#)", (error, detail) => {
    const h = reporter();
    h.report(error);
    expect(h.show).toHaveBeenCalledExactlyOnceWith({
      type: "error",
      message: "Farol could not open its window",
      detail,
    });
    expect(h.write).toHaveBeenCalledExactlyOnceWith(
      `FAROL_WINDOW_FAILURE:${detail.split("Code: ")[1]}\n`,
    );
  });

  it("keeps one box open at a time", async () => {
    const h = reporter();
    h.report(new Error("A_FAILED"));
    h.report(new Error("A_FAILED"));
    expect(h.show).toHaveBeenCalledTimes(1);
    expect(h.write).toHaveBeenCalledTimes(2);
    h.dismiss();
    await Promise.resolve();
    await Promise.resolve();
    h.report(new Error("A_FAILED"));
    expect(h.show).toHaveBeenCalledTimes(2);
  });

  // A failed start has its own notice, and a Farol that is leaving is not
  // "still running".
  it.each([
    ["before startup succeeded", { succeeded: false }],
    ["during a Quit", { quitInProgress: true }],
    ["during an update", { installedUpdateAdmission: true }],
  ])("writes only the line %s", (_name, state) => {
    const h = reporter({}, [], state);
    h.report(new Error("A_FAILED"));
    expect(h.show).not.toHaveBeenCalled();
    expect(h.write).toHaveBeenCalledExactlyOnceWith(
      "FAROL_WINDOW_FAILURE:A_FAILED\n",
    );
  });

  it("can still show the next failure when a box could not be shown", () => {
    const h = reporter();
    h.show.mockImplementationOnce(() => {
      throw new Error("DIALOG");
    });
    expect(() => h.report(new Error("A_FAILED"))).not.toThrow();
    h.report(new Error("A_FAILED"));
    expect(h.show).toHaveBeenCalledTimes(2);
  });

  it("shows nothing to a launch nobody is watching", () => {
    for (const h of [
      reporter({ FAROL_E2E: "1" }),
      reporter({}, ["--owner-background-only"]),
    ]) {
      h.report(new Error("A_FAILED"));
      expect(h.show).not.toHaveBeenCalled();
      expect(h.write).toHaveBeenCalledTimes(1);
    }
  });
});
