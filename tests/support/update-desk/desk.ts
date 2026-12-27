// The disposable machines of the update suite. One build makes two releases of
// Farol from this tree: the desktop's own code bundled around a stand-in for
// Electron, and the Go binary built with the Linux desk seam (pkg/trace), which
// also stands in for GitHub and names the extractor. Each
// machine is a home with the old release in ~/Applications, a profile, a GitHub
// that publishes both, and a stand-in for PlistBuddy; the desk build writes down what
// it would open and checks no signature. Nothing
// outside the machine's folder is written.
import { execFile, execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { promisify } from "node:util";

import { build as bundle, type Plugin } from "esbuild";

// @ts-expect-error the tooling scripts carry no types
import { treeDigest } from "../../../tooling/artifact-digest.mjs";
// @ts-expect-error the tooling scripts carry no types
import { createBuildIdentity } from "../../../tooling/build-identity-contract.mjs";

const repository = path.resolve(import.meta.dirname, "../../..");
const support = import.meta.dirname;
const sha256 = (bytes: Buffer | string) =>
  createHash("sha256").update(bytes).digest("hex");

const goarch = process.arch === "x64" ? "amd64" : process.arch;

/** The Go tool over the desk seam. A failure says which command it was. */
async function go(verb: "build" | "test" | "vet", ...args: string[]) {
  const command = [verb, "-tags", "farol_linux_desk", ...args];
  try {
    const { stdout } = await promisify(execFile)("go", command, {
      cwd: repository,
      env: { ...process.env, GOARCH: goarch },
      timeout: 130_000,
      maxBuffer: 16 * 1024 * 1024,
    });
    return stdout;
  } catch (error) {
    const { stdout, stderr } = error as { stdout?: string; stderr?: string };
    throw new Error(
      `failed: go ${command.join(" ")}\n${stdout ?? ""}${stderr ?? ""}`,
      { cause: error },
    );
  }
}

/** No other gate builds with the tag, so the seam's own tests run here. */
async function checkSeam() {
  const release = "./apps/engine/modules/release/infra";
  const packages = [
    "./pkg/trace",
    `${release}/clients/host`,
    ...["move", "probe", "execution", "verification"].map(
      (name) => `${release}/native/${name}`,
    ),
  ];
  await go("vet", ...packages);
  const said = await go(
    "test",
    "-count=1",
    "-run",
    "TestTheDesk|TestTheMachine",
    ...packages,
  );
  const ran = said
    .split("\n")
    .filter((line) => /^ok\s/u.test(line) && !line.includes("no tests to run"));
  if (ran.length !== packages.length)
    throw new Error(`the desk seam's tests did not all run:\n${said}`);
}

export const releases = {
  old: { version: "0.4.0-owner.beta.1", buildVersion: "1" },
  new: { version: "0.4.0-owner.beta.2", buildVersion: "2" },
} as const;
export type Release = keyof typeof releases;

/** The desktop's Electron, GitHub and macOS lock, as this machine has them. */
function seams(): Plugin {
  const at = (name: string) => path.join(support, name);
  return {
    name: "update-desk",
    setup(build) {
      build.onResolve({ filter: /^electron$/ }, () => ({
        path: at("electron.ts"),
      }));
      build.onResolve({ filter: /^original-fs$/ }, () => ({
        path: at("fs.ts"),
      }));
      build.onResolve({ filter: /^node:https$/ }, () => ({
        path: at("https.ts"),
      }));
      build.onResolve({ filter: /lock\/open(\.ts)?$/ }, () => ({
        path: path.join(repository, "src/pkg/lock/linux.ts"),
      }));
      // A startup boundary keeps only a code; a failed run has to say why.
      build.onLoad({ filter: /host\/reason\.ts$/ }, async (file) => {
        const source = await fs.promises.readFile(file.path, "utf8");
        const caught =
          "  } catch (error) {\n    throw new StartupBoundaryFailure(";
        if (!source.includes(caught)) throw new Error("boundary not found");
        return {
          contents: source.replace(
            caught,
            "  } catch (error) {\n    console.error(phase, error);\n    throw new StartupBoundaryFailure(",
          ),
          loader: "ts",
        };
      });
      build.onLoad({ filter: /update-slot-observer\.mjs$/ }, async (file) => {
        const source = await fs.promises.readFile(file.path, "utf8");
        const tool = '"/usr/libexec/PlistBuddy"';
        if (!source.includes(tool)) throw new Error("PlistBuddy not found");
        return { contents: source.replace(tool, "deskPlistBuddy") };
      });
    },
  };
}

const plistBuddyBanner = `
import { existsSync as deskExists } from "node:fs";
import { fileURLToPath as deskFile } from "node:url";
import deskPath from "node:path";
let deskAt = deskPath.dirname(deskFile(import.meta.url));
while (!deskExists(deskPath.join(deskAt, "desk.json")) && deskAt !== deskPath.dirname(deskAt))
  deskAt = deskPath.dirname(deskAt);
const deskPlistBuddy = deskPath.join(deskAt, "bin/PlistBuddy.cjs");
`;

async function bundles(into: string) {
  const common = {
    bundle: true,
    platform: "node" as const,
    target: "node24",
    logLevel: "warning" as const,
    define: {
      "process.env.WS_NO_BUFFER_UTIL": '"1"',
      "process.env.WS_NO_UTF_8_VALIDATE": '"1"',
    },
    plugins: [seams()],
  };
  await bundle({
    ...common,
    entryPoints: [path.join(support, "app.ts")],
    outfile: path.join(into, "main.cjs"),
    format: "cjs",
  });
  for (const [entry, name, banner] of [
    [path.join(support, "package.mjs"), "update-package.mjs", ""],
    ["tooling/update-slot.mjs", "update-slot.mjs", plistBuddyBanner],
    ["tooling/update-obligations.mjs", "update-obligations.mjs", ""],
  ] as const)
    await bundle({
      ...common,
      entryPoints: [path.resolve(repository, entry)],
      outfile: path.join(into, name),
      format: "esm",
      banner: { js: banner },
    });
}

const write = (file: string, content: string | Buffer, mode = 0o644) => {
  fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o755 });
  fs.writeFileSync(file, content, { mode });
  fs.chmodSync(file, mode);
};

async function image(
  directory: string,
  release: Release,
  shared: string,
  extractorSha256: string,
): Promise<Readonly<{ app: string; identity: Identity; digest: string }>> {
  const app = path.join(directory, release, "Farol.app");
  const resources = path.join(app, "Contents/Resources/app");
  fs.mkdirSync(resources, { recursive: true, mode: 0o755 });
  const { version, buildVersion } = releases[release];
  const identity = createBuildIdentity({
    version,
    buildVersion,
    updateChannel: "github-owner-beta",
    builtAt: "2026-10-04T00:00:00.000Z",
    sourceCommit: (release === "old" ? "b" : "d").repeat(40),
    sourceTreeDigest: (release === "old" ? "c" : "e").repeat(64),
    sourceDirty: false,
  }) as Identity;
  const binary = path.join(resources, "farol-backend");
  await go(
    "build",
    "-trimpath",
    "-ldflags",
    [
      `-X github.com/legrch/farol/apps/engine/boot.BuildID=${identity.buildId}`,
      // The pinned extractor is the signed macOS build; here the Python oracle
      // it replaced extracts.
      `-X github.com/legrch/farol/apps/engine/modules/release/infra/native/verification.deskExtractor=${extractorSha256}`,
    ].join(" "),
    "-o",
    binary,
    "./apps/engine/cmd/farol",
  );
  fs.chmodSync(binary, 0o755);
  const bytes = fs.readFileSync(binary);
  write(path.join(resources, "build-identity.json"), JSON.stringify(identity));
  const core = {
    schema: "farol-core-artifact/1",
    build: {
      buildId: identity.buildId,
      sourceSHA: identity.sourceCommit,
      sourceTreeDigest: identity.sourceTreeDigest,
      platform: { goos: "linux", goarch },
    },
    binary: {
      path: "farol-backend",
      size: bytes.length,
      sha256: sha256(bytes),
    },
  };
  write(path.join(resources, "core-artifact.json"), JSON.stringify(core));
  // What the engine reads before it starts its own image as the helper.
  write(
    path.join(resources, "build-manifest.json"),
    JSON.stringify({
      schema: 4,
      sourceMode: "head-exact",
      inputExact: true,
      dirty: false,
      inputLedgerSha256: sha256(identity.buildId),
      product: "Farol",
      bundleId: "io.github.legrch.farol",
      version,
      buildId: identity.buildId,
      sourceCommit: identity.sourceCommit,
      sourceTreeDigest: identity.sourceTreeDigest,
      entries: ["core-artifact.json", "farol-backend"],
      entrySha256: {
        "core-artifact.json": sha256(JSON.stringify(core)),
        "farol-backend": sha256(bytes),
      },
      core,
    }),
  );
  fs.cpSync(shared, resources, { recursive: true });
  write(
    path.join(app, "Contents/Info.plist"),
    `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>io.github.legrch.farol</string>
<key>CFBundleShortVersionString</key><string>${version.split("-")[0]}</string>
<key>CFBundleVersion</key><string>${buildVersion}</string>
</dict></plist>
`,
  );
  // What the launcher of the real bundle does: run the app beside it.
  write(
    path.join(app, "Contents/MacOS/Farol"),
    `#!/bin/sh\nexec "${process.execPath}" "$@"\n`,
    0o755,
  );
  write(
    path.join(
      app,
      "Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron",
    ),
    "#!/bin/sh\n",
    0o755,
  );
  return { app, identity, digest: await treeDigest(app) };
}
type Identity = Readonly<{
  version: string;
  buildVersion: string;
  buildId: string;
  sourceCommit: string;
  sourceTreeDigest: string;
}>;

const zip = `
import json, os, stat, sys, zipfile
app, artifact, out = sys.argv[1:]
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED, compresslevel=1) as archive:
    archive.write(artifact, "artifact.json")
    for directory, _, files in os.walk(app):
        relative = os.path.relpath(directory, os.path.dirname(app))
        info = zipfile.ZipInfo(relative + "/")
        info.external_attr = (stat.S_IFDIR | stat.S_IMODE(os.stat(directory).st_mode)) << 16
        archive.writestr(info, b"")
        for name in files:
            archive.write(os.path.join(directory, name), os.path.join(relative, name))
`;

/** One release as GitHub publishes it: its manifest and its archive. */
function publish(
  github: string,
  scratch: string,
  made: Awaited<ReturnType<typeof image>>,
) {
  const { identity, digest, app } = made;
  const tag = `v${identity.version}`;
  const archiveName = `Farol-${identity.version}-darwin-arm64.zip`;
  const claims = {
    product: "Farol",
    bundleId: "io.github.legrch.farol",
    version: identity.version,
    buildVersion: identity.buildVersion,
    sourceCommit: identity.sourceCommit,
    sourceTreeDigest: identity.sourceTreeDigest,
    buildId: identity.buildId,
    artifactSha256: digest,
    sourceDirty: false,
    notarized: false,
  };
  const artifact = path.join(scratch, `${tag}.artifact.json`);
  write(
    artifact,
    JSON.stringify({
      schema: 6,
      ...claims,
      updateChannel: "github-owner-beta",
      signing: { kind: "unsigned" },
    }),
  );
  const archive = path.join(scratch, archiveName);
  execFileSync("/usr/bin/python3", ["-c", zip, app, artifact, archive]);
  const bytes = fs.readFileSync(archive);
  const manifest = JSON.stringify({
    schema: "farol.github-release/1",
    repository: "legrch/farol",
    channel: "owner-beta",
    ...claims,
    archiveSha256: sha256(bytes),
    archiveName,
    archiveSize: bytes.length,
    platform: "darwin",
    arch: "arm64",
    signing: "unsigned",
  });
  const base = `https://github.com/legrch/farol/releases`;
  const assets = [
    ["farol-release.json", Buffer.from(manifest)],
    [archiveName, bytes],
  ] as const;
  for (const [name, content] of assets)
    write(
      path.join(github, encodeURIComponent(`${base}/download/${tag}/${name}`)),
      content,
    );
  return {
    tag_name: tag,
    draft: false,
    prerelease: true,
    html_url: `${base}/tag/${tag}`,
    assets: assets.map(([name, content]) => ({
      name,
      browser_download_url: `${base}/download/${tag}/${name}`,
      size: content.length,
      state: "uploaded",
    })),
  };
}

/** Both releases, built once. */
export async function buildDesk(directory: string) {
  await checkSeam();
  const shared = path.join(directory, "shared");
  const extractor = fs.readFileSync(
    path.join(repository, "resources/native/update_archive.py"),
  );
  write(path.join(shared, "update-archive.py"), extractor, 0o755);
  await bundles(shared);
  const pin = sha256(extractor);
  const old = await image(directory, "old", shared, pin);
  const next = await image(directory, "new", shared, pin);
  const github = path.join(directory, "github");
  const published = [old, next].map((made) =>
    publish(github, path.join(directory, "scratch"), made),
  );
  write(
    path.join(
      github,
      encodeURIComponent(
        "https://api.github.com/repos/legrch/farol/releases?per_page=100",
      ),
    ),
    JSON.stringify(published.reverse()),
  );
  return { directory, github, images: { old, new: next } };
}
export type Desk = Awaited<ReturnType<typeof buildDesk>>;
