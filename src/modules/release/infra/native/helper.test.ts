import { execFileSync } from "node:child_process";
import { afterEach, describe, expect, it, vi } from "vitest";
import { captureInstalledProcessStart } from "./helper";

const canonical = () =>
  execFileSync("/bin/ps", ["-p", String(process.pid), "-o", "lstart="], {
    encoding: "utf8",
    env: { PATH: "/usr/bin:/bin", LC_ALL: "C" },
  }).trim();

describe.skipIf(process.platform !== "darwin")(
  "installed process start",
  () => {
    afterEach(() => vi.unstubAllEnvs());
    it("captures the installed process identity in the canonical locale", async () => {
      vi.stubEnv("LC_ALL", "en_GB.UTF-8");
      expect(await captureInstalledProcessStart(process.pid)).toBe(canonical());
    });
    it("captures the process start in the system timezone used by the Go helper", async () => {
      vi.stubEnv("TZ", "Pacific/Honolulu");
      expect(await captureInstalledProcessStart(process.pid)).toBe(canonical());
    });
  },
);
