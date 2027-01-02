#!/usr/bin/env node
import fs from "node:fs";
import { spawnSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { enforcementSwitch } from "./architecture-enforcement.mjs";

const modulePath = "github.com/legrch/farol";
const modules = new Set(["computer", "task", "chat", "release"]);
// Where the engine's cmd, boot and modules live, and where its kernel lives.
const engineRoot = "apps/engine";
const kernelRoot = "apps/engine/kernel";
const inEngine = (name) => path.posix.relative(engineRoot, name);
// The typed inbound calls. Only modules/<module>/inbound/rpc, their kit, boot and the
// generated contracts reach these libraries, and only the packages named here: a server,
// telemetry or a transport of netgex or connect is admitted nowhere. The table
// of commands is of the same library and belongs to boot and the command
// adapters alone (ADR-0003).
const rpcLibraries = [
  "github.com/legrch/netgex",
  "connectrpc.com/connect",
  "google.golang.org/protobuf",
];
const inside = (specifier, library) =>
  specifier === library || specifier.startsWith(`${library}/`);
const commandTable = "github.com/legrch/netgex/command";
const libraryAdmitted = (zone, specifier) => {
  if (specifier === commandTable)
    return zone.kind === "boot" || zone.layer === "cli";
  const contract =
    specifier === "connectrpc.com/connect/v2" ||
    inside(specifier, "google.golang.org/protobuf");
  if (zone.kind === "contract") return contract;
  return (
    (zone.kind === "boot" || zone.layer === "rpc" || zone.calls) &&
    (contract ||
      specifier === "github.com/legrch/netgex/rpc" ||
      specifier === "github.com/legrch/netgex/errx")
  );
};
const pureStandard = new Set([
  // Exact pure Unicode APIs used by Computer; no x/text namespace wildcard.
  "golang.org/x/text/cases",
  "golang.org/x/text/collate",
  "golang.org/x/text/language",
  "golang.org/x/text/unicode/norm",
  "bytes",
  "cmp",
  "crypto/sha256",
  "encoding/base32",
  "encoding/base64",
  "encoding/binary",
  "encoding/hex",
  "encoding/json",
  "encoding/xml",
  "errors",
  "fmt",
  "hash",
  "hash/adler32",
  "hash/crc32",
  "hash/crc64",
  "hash/fnv",
  "math",
  "math/big",
  "math/bits",
  "net/netip",
  "regexp",
  "regexp/syntax",
  "slices",
  "sort",
  "strconv",
  "strings",
  "time",
  "unicode",
  "unicode/utf8",
  "unicode/utf16",
]);
const pureSelectors = new Map([
  // Fixed-input SHA-256 has no ambient entropy, IO or clock access.
  ["crypto/sha256", new Set(["Sum256"])],
  [
    "fmt",
    new Set([
      "Errorf",
      "Sprintf",
      "Sprint",
      "Sprintln",
      "Stringer",
      "Formatter",
      "State",
      "GoStringer",
    ]),
  ],
  [
    "time",
    new Set([
      "Duration",
      "Time",
      "Month",
      "Weekday",
      "Location",
      "ParseError",
      "UTC",
      "Nanosecond",
      "Microsecond",
      "Millisecond",
      "Second",
      "Minute",
      "Hour",
      "January",
      "February",
      "March",
      "April",
      "May",
      "June",
      "July",
      "August",
      "September",
      "October",
      "November",
      "December",
      "Sunday",
      "Monday",
      "Tuesday",
      "Wednesday",
      "Thursday",
      "Friday",
      "Saturday",
      "Date",
      "Unix",
      "UnixMilli",
      "UnixMicro",
      "ParseInLocation",
      "ParseDuration",
      "FixedZone",
      "ANSIC",
      "UnixDate",
      "RubyDate",
      "RFC822",
      "RFC822Z",
      "RFC850",
      "RFC1123",
      "RFC1123Z",
      "RFC3339",
      "RFC3339Nano",
      "Kitchen",
      "Stamp",
      "StampMilli",
      "StampMicro",
      "StampNano",
      "DateTime",
      "DateOnly",
      "TimeOnly",
      "Layout",
    ]),
  ],
  [
    "context",
    new Set([
      "Context",
      "CancelFunc",
      "CancelCauseFunc",
      "Canceled",
      "DeadlineExceeded",
      "Background",
      "TODO",
      "WithValue",
      "WithCancel",
      "WithCancelCause",
      "Cause",
      "WithoutCancel",
    ]),
  ],
]);

// ADR-0002: one closed vocabulary admits package AND file names. It is an
// admission list, not a dictionary or word splitter; add a word only in review.
// The first block is ADR-0001's list; later blocks name the ADR-0002 request.
// The last two blocks are the G2b vocabulary the owner approved on 2026-11-27
// (doc 36): directory words plus `selftest`, `json` and `codec`, then the file
// stems. Plurals, `native`, the six catch-alls and platform placeholders stay
// out. `helper` and `record` appear in that approval but stay catch-all names,
// which win in nameReports.
const words = new Set(
  `access account admission approval archive authority boot browse browser
  catalogue checkpoint claude client clock codex connector container control
  conversation desktop domain egress execution farol filesystem gate git guard handle handoff id inference
  intent ipc journal lease lifecycle main migration mutation observation output
  parent policy port process provider rejection release repo reservation resolver response
  result state stream task turn update workflow workspace
  budget credential history model openai peer plan progress recovery settings thread
  audit channel check clone connection dev document identity input inspect lock
  machine move probe protocol route scratch slot stop tree wait
  activation chat cli computer install ledger publication read relay
  retirement session
  descriptor digest exchange failure fake fence fields limit page profile root
  contract doc server service unsupported
  cleanup custody guide remove stable stage
  hold host macho measure mount namespace path platform python scope spawn watchdog
  integration startup updater error detail selftest json codec
  reduction proof sighting
  owner search observe operations list prepare retained preservation cancel runtime
  relaunch context write delivery publish execute operation anchor refusal
  bootstrap current start binding health retention snapshot submission verifier
  apply polling selection resolve source create terminal continue empty held
  inspection message deliver live mutate request admit close compare drain
  durable qualification verification authorize deadline decimal disk installation restore
  retired store transition availability binary buffer cache completed confinement
  consent cursor download edit effect estimate frame invocation launch lifetime
  mapping memory milestone parser plist proxy queue quit reader select usage
  verify websocket boundary derive evidence readiness rollback xml
  metadata preserved system closed interrupted fresh shell terminated capability capture
  config predecessor record revoke sweep approve describe marker renewal resume
  settled withdraw authorization capacity continuity discover freeze guest
  ingress inventory outcome prepared ready repository run status acknowledge verdict
  acknowledged acquire advertisement archived assess attribute begin bind bound
  canonical cold confirm consume consumer decoder delta digester directory event
  file filter follow grant graph helper infer latest launcher log original pack
  packet pipe promote refresh registry renew retain revision selector serve
  staging surface swap tick borrow bridge child claim command composer deactivate
  dispatch external fingerprint finish fixture fuse image initialize installed
  interop later look lookup merge observer offer open packaged parse portable preparer
  preserve proof protection receipt reconcile reconnect recorder recover
  refresher reverify runner send shared signature storage summarize summarizer
  trace transport validator vault window wire
    assembly lazy once tunnel folder envelope socket work uuid daemon agent agentpublication agentgrant candidate preview
    origin recorders reach sparkle supervise walk scan change executable argument place report fault
    versions job`
    .trim()
    .split(/\s+/u),
);
const catchAllNames = new Set([
  "util",
  "utils",
  "common",
  "helper",
  "helpers",
  "types",
  "values",
  "misc",
  "manager",
  "info",
  "record",
  "base",
  "impl",
]);
// The one file, with its test, that lies directly in the domain of a module: every
// error value of that domain, so a caller writes domain.ErrNotFound.
const domainErrors = /\/modules\/[^/]+\/domain\/errors(?:_test)?\.go$/u;

// Go applies these file-name constraints itself (go/build goodOSArchFile with
// internal/syslist at Go 1.27.3). "unix" is a build tag, never a file suffix.
const toolchainOS = new Set(
  `aix android darwin dragonfly freebsd hurd illumos ios js linux nacl netbsd
  openbsd plan9 solaris wasip1 windows zos`
    .trim()
    .split(/\s+/u),
);
const toolchainArch = new Set(
  `386 amd64 amd64p32 arm armbe arm64 arm64be loong64 mips mipsle mips64
  mips64le mips64p32 mips64p32le ppc ppc64 ppc64le riscv riscv64 s390 s390x
  sparc sparc64 wasm`
    .trim()
    .split(/\s+/u),
);
// Migration rules report everywhere and block only in migrated scopes listed
// in the enforcement file. Every other rule in this checker always blocks.
const migrationCodes = [
  "GO_PACKAGE_NAME",
  "GO_PACKAGE_DIR",
  "GO_FILE_WORD",
  "GO_CATCH_ALL_NAME",
  "GO_TEST_ORPHAN",
  "GO_TEST_MISSING",
  "GO_BOOT_TEST",
  "GO_BOOT_FILE",
  "GO_BOOT_LOGIC",
  "GO_OPERATION_SHAPE",
  "GO_CAPABILITY_DIRECTION",
  "GO_INFRA_SERVICE",
  "GO_DTO_ALIAS",
  "GO_PORT_NAME",
  "GO_PORT_METHOD",
  // ADR-0004: passive ports, capabilities behind ports, formats and errors.
  "GO_PORT_SHAPE",
  "GO_PORT_IMPORT",
  "GO_CAPABILITY_IMPORT",
  "GO_APP_FORMAT",
  "GO_ERROR_TEXT",
  "GO_ERROR_INLINE",
  "GO_CONTRACT_SERVICE",
  "GO_PORT_VALUE",
  // ADR-0007: inbound gives out only its own responses.
  "GO_INBOUND_VALUE",
  // ADR-0002: no folder of transports.
  "GO_TRANSPORT_ROOT",
  // ADR-0004: one role file with the public type and New per package.
  "GO_ROLE_FILE",
  // ADR-0002: a rule of the kernel is written once.
  "GO_KERNEL_COPY",
  // ADR-0002 decision 4: one file per client or peer operation.
  "GO_CLIENT_FILE",
  // ADR-0002 decision 4: the shape of a service folder and of its use cases.
  "GO_SERVICE_FILE",
  "GO_USECASE_ORDER",
  "GO_SERVICE_EXTRA",
  "GO_INTERNAL_EXPORT",
  // ADR-0002: a function is not written on one line.
  "GO_ONE_LINE",
  // ADR-0002: infra of a module is the mirror of app/ports.
  "GO_INFRA_SHAPE",
  // ADR-0002: an imported package of a module has its name and its role.
  "GO_IMPORT_NAME",
  "GO_IMPORT_HIDDEN",
];
// These two are too many for a row each: they report counts by scope until a
// scope is migrated, and `--rule` lists them.
const countedCodes = ["GO_IMPORT_NAME", "GO_IMPORT_HIDDEN"];
// The folders below a module's infra, each one level deep. There is no
// exception.
const infraKinds = new Set(["clients", "peers", "repos"]);
const scopes = [
  "boot",
  "chat",
  "cmd",
  "command",
  "computer",
  "gen",
  "pkg",
  "release",
  "task",
  "tests",
  "transport",
];
// What the constructor New of a package in each outer layer makes, and the file
// it stands in, repo.go for Repo. GO_ROLE_FILE asks the same of inbound/rpc.
const layerTypes = [
  [/\/infra\/repos\//u, "Repo"],
  [/\/infra\/(?:clients|peers)\//u, "Client"],
  [/\/inbound\/peers\//u, "Server"],
];
// The kits that move bytes between a peer and a module's adapter: the envelope of
// a call, its framed server and the private socket. They know no application.
const framedKits = new Set(["envelope", "server", "socket"]);
// The kit of a call and its answer, whose Request only its server makes.
const envelopeKit = "pkg/envelope";
// The framed kit that asks a typed method. It alone reaches the call libraries,
// and only the typed adapters and boot reach it.
const callKit = "pkg/invocation";
// All they may name of the generated wire: the envelope, and what is asked of a
// method by the name a peer sent.
const envelopeNames = new Set(
  `Request Response Outcome Fault Identity Context Handshake Status Call
  ProtocolMajor ProtocolMinor MaxConsecutiveInvalidRequests MethodNames
  KnownMethod RequiresOperationID AnsweredInOrder Validate Schema`.split(
    /\s+/u,
  ),
);
// The kit of a one-shot command: the inherited streams.
const commandKits = new Set(["pipe"]);
const enforcementFile = "tooling/go-architecture-enforcement.json";
// Every composition lives in boot/container, so boot holds the application, its
// command table and its server, and nothing else.
const bootFiles = new Set(["app", "commands", "server"]);
// ADR-0005 names the container, one file for each module and its subjects, with
// the calls that each opens, and the start, the close and the one-shot roots.
const containerFiles = new Set([
  "authority",
  "chat",
  "chatingress",
  "claude",
  "close",
  "commands",
  "computer",
  "computeringress",
  "connector",
  "connectorcalls",
  "container",
  "conversation",
  "operations",
  "profile",
  "serve",
  "settings",
  "shared",
  "task",
  "workspace",
]);
// Fixtures construct these owners. Only their concrete wiring structs are public.
const serveOwners = new Map([
  ["boot/container/chatingress.go", ["ChatIngress"]],
  ["boot/container/computeringress.go", ["ComputerIngress"]],
  ["boot/container/connector.go", ["Connector", "ConnectorParts"]],
]);
const bootLineBudget = 400;
// ADR-0007: who may call a module. rpc is a described method, cli a command of the
// program, jobs the engine's own schedule, peers a neighbour.
const inboundKinds = new Set(["rpc", "cli", "jobs", "peers"]);
// What no command reaches: a package of the engine or a kit that no command
// imports, on any platform the engine is built for, is dead code. An exception names
// its reason, and one that is no longer needed is refused too.
const engineCommand = `${engineRoot}/cmd/farol`;
const unreachedPackages = new Map([
  ["pkg/fake", "values that tests of several modules share"],
]);
const buildTargets = [
  ["darwin", "arm64", "arm64.v8.0"],
  ["darwin", "amd64", "amd64.v1"],
  ["linux", "amd64", "amd64.v1"],
  ["linux", "arm64", "arm64.v8.0"],
];
// The toolchain of go.mod: go1.1 to go1.27 are tags of its build.
const goVersion = "1.27.3";
const goRelease = Number(goVersion.split(".")[1]);
// ADR-0001 session protocols keep role-style methods. Exempt exact service
// package paths only by owner decision; none is listed yet.
const sessionPackages = new Set([]);
const dtoPattern = /^(.*?)(Command|Query|Request|Response|Result|View)$/u;
// ADR-0003: a module command adapter (modules/<module>/inbound/cli/...) is its own
// scope, so its migration rules block from the first file instead of waiting for
// its module to migrate.
const scopeOf = (file) => {
  const parts = inEngine(file).split("/");
  if (parts[0] === "modules" && parts[1])
    return parts[2] === "inbound" && parts[3] === "cli" ? "command" : parts[1];
  if (["boot", "cmd"].includes(parts[0])) return parts[0];
  // The kernel is shared code like the kits, so it keeps their scope.
  return file.startsWith(`${kernelRoot}/`) ? "pkg" : file.split("/")[0];
};
const enforcement = enforcementSwitch({
  file: enforcementFile,
  version: 3,
  codes: migrationCodes,
  scopes,
  scopeOf,
  prefix: "GO",
  label: "Go",
  command: "node tooling/check-go-architecture.mjs",
  counted: countedCodes,
});
const enforce = enforcement.enforce;

// Parse stem(_goos)?(_goarch)?(_test)?.go exactly as the Go toolchain reads
// suffixes. Any other underscore makes the name invalid (null).
function goFileName(base) {
  if (!base.endsWith(".go")) return null;
  const parts = base.slice(0, -3).split("_");
  const test = parts.length > 1 && parts.at(-1) === "test";
  if (test) parts.pop();
  const stem = parts.shift();
  if (!/^[a-z][a-z0-9]*$/u.test(stem)) return null;
  const [first, second] = parts;
  const valid =
    parts.length === 0 ||
    (parts.length === 1 &&
      (toolchainOS.has(first) || toolchainArch.has(first))) ||
    (parts.length === 2 && toolchainOS.has(first) && toolchainArch.has(second));
  if (!valid) return null;
  return { stem, platform: parts.join("_"), test };
}

// The //go:build line of a file. Only blank lines and comments may stand before
// it, and what a block comment holds is no directive.
function buildLine(source) {
  const header = /\s*(?:\/\*[\s\S]*?\*\/|\/\/([^\n]*)(?:\n|$))/uy;
  for (let match; (match = header.exec(source));) {
    const line = /^go:build[ \t]+(.+)$/u.exec(match[1]?.trimEnd() ?? "")?.[1];
    if (line) return line;
  }
  return undefined;
}

// The one fallback of a package is unsupported.go, and no build for macOS reads it.
function fallback(file, source) {
  return (
    path.posix.basename(file) === "unsupported.go" &&
    /(?:^|&&\s*)!darwin\b/u.test(buildLine(source) ?? "") &&
    !buildLine(source).includes("||")
  );
}

// Whether the build of the package for one target reads this file: its name and
// its //go:build line, as go/build decides it. The tags are those of
// tooling/go-backend-build.mjs, which builds the backend without cgo and for the oldest level
// of a processor; a tag of our own is never set there.
function builtFor(name, source, [os, arch, level]) {
  for (const part of name?.platform ? name.platform.split("_") : [])
    if (part !== os && part !== arch) return false;
  const line = buildLine(source);
  if (!line) return true;
  const set = (tag) => {
    const release = /^go1\.(\d+)$/u.exec(tag)?.[1];
    return release
      ? Number(release) <= goRelease
      : [os, arch, level, "unix", "gc"].includes(tag);
  };
  const terms = line.match(/&&|\|\||[!()]|[\w.]+/gu) ?? [];
  let at = 0;
  const any = () => {
    let value = all();
    while (terms[at] === "||") {
      at++;
      const next = all();
      value = value || next;
    }
    return value;
  };
  const all = () => {
    let value = one();
    while (terms[at] === "&&") {
      at++;
      const next = one();
      value = value && next;
    }
    return value;
  };
  const one = () => {
    const term = terms[at++];
    if (term === "!") return !one();
    if (term !== "(") return set(term);
    const value = any();
    at++;
    return value;
  };
  return any();
}

// `edges` holds the local imports of one file and the targets that build it.
function unreachedReports(packages, clauses, edges, add) {
  // Without the engine's command there is no program to reach a package from.
  if (!clauses.get(engineCommand)?.has("main")) return;
  const reached = new Set();
  for (const target of buildTargets) {
    const imported = new Map();
    for (const { directory, targets, locals } of edges)
      if (targets.includes(target))
        imported.set(directory, [
          ...(imported.get(directory) ?? []),
          ...locals,
        ]);
    const queue = [...packages].filter(
      (directory) =>
        directory.split("/").includes("cmd") &&
        clauses.get(directory)?.has("main"),
    );
    const seen = new Set(queue);
    for (const directory of queue)
      for (const local of imported.get(directory) ?? [])
        if (!seen.has(local)) {
          seen.add(local);
          queue.push(local);
        }
    for (const directory of seen) reached.add(directory);
  }
  for (const directory of packages)
    if (
      (inside(directory, engineRoot) || inside(directory, "pkg")) &&
      !reached.has(directory) &&
      !unreachedPackages.has(directory)
    )
      add(
        "GO_UNREACHED_PACKAGE",
        directory,
        "No command imports this package on darwin or linux: delete it, or name it in unreachedPackages with its reason",
      );
  for (const directory of unreachedPackages.keys())
    if (reached.has(directory))
      add(
        "GO_UNREACHED_EXCEPTION",
        directory,
        "A command imports this package: remove its exception",
      );
}

// ADR-0002: a kernel package is shared, so two owners import it: a module, boot,
// a kit or another package of the kernel's values. Test imports are no edges, and
// a file that no supported target builds uses nothing.
function kernelUserReports(packages, clauses, edges, add) {
  // As with reach, only a whole program says who uses a package.
  if (!clauses.get(engineCommand)?.has("main")) return;
  const values = `${kernelRoot}/domain`;
  const ownerOf = (directory) => {
    const own = inEngine(directory).split("/");
    if (own[0] === "modules") return own[1];
    if (own[0] === "boot") return "boot";
    if (inside(directory, "pkg")) return directory.split("/", 2).join("/");
    return inside(directory, values) ? directory : null;
  };
  const users = new Map(
    [...packages]
      .filter((directory) => path.posix.dirname(directory) === values)
      .map((directory) => [directory, new Set()]),
  );
  for (const { directory, targets, locals } of edges) {
    const owner = targets.length ? ownerOf(directory) : null;
    if (owner) for (const local of locals) users.get(local)?.add(owner);
  }
  for (const [directory, owners] of users)
    if (owners.size < 2)
      add(
        "GO_KERNEL_USERS",
        directory,
        "Fewer than two owners import this kernel package: move it into its one user",
      );
}

function nameReports(file, zone, tokens, report) {
  const directory = path.posix.dirname(file);
  const leaf = path.posix.basename(directory);
  const clause = tokens.findIndex(
    (token) => token.kind === "identifier" && token.value === "package",
  );
  const declared = clause >= 0 ? tokens[clause + 1]?.value : undefined;
  for (const name of new Set([leaf, declared].filter(Boolean))) {
    if (catchAllNames.has(name))
      report("GO_CATCH_ALL_NAME", directory, `Catch-all package name: ${name}`);
    else if (!words.has(name))
      report(
        "GO_PACKAGE_NAME",
        directory,
        `Package name outside the admitted vocabulary: ${name}`,
      );
  }
  const expected = ["cmd", "devtool", "launcher"].includes(zone.kind)
    ? "main"
    : leaf;
  if (declared && declared !== expected)
    report(
      "GO_PACKAGE_DIR",
      directory,
      `Package clause ${declared} must equal ${expected}`,
    );
  const stem = goFileName(path.posix.basename(file))?.stem;
  if (!stem) return;
  if (stem === "record" && recordsOperation(file, tokens)) return;
  if (catchAllNames.has(stem))
    report(
      "GO_CATCH_ALL_NAME",
      file,
      `Catch-all production file name: ${stem}`,
    );
  else if (
    !words.has(stem) &&
    !domainErrors.test(file) &&
    !(inEngine(directory) === "boot" && bootFiles.has(stem)) &&
    !(inEngine(directory) === "boot/container" && containerFiles.has(stem)) &&
    !namesOwnFunction(tokens, stem) &&
    !(
      /^modules\/[^/]+\/infra\/repos\//u.test(inEngine(directory)) &&
      !refusedStems.has(stem) &&
      declarations(tokens).functions.some(
        (fn) =>
          fn.receiver && exported(fn.name) && namesOperation(fn.name, stem),
      )
    ) &&
    !(
      zone.service &&
      !refusedStems.has(stem) &&
      declarations(tokens).functions.some(
        (fn) => namesOperation(fn.name, stem) && operationOf(tokens, fn),
      )
    )
  )
    report(
      "GO_FILE_WORD",
      file,
      `File name outside the admitted vocabulary: ${stem}`,
    );
}

// ADR-0002 refuses these stems by name, so no method can admit one.
const refusedStems = new Set(
  `value controller adapter shape group links native events errors
  darwin linux unix other`.split(/\s+/u),
);

// A file may also carry the name of an exported method or function it declares.
const namesOwnFunction = (tokens, stem) =>
  !refusedStems.has(stem) &&
  declarations(tokens).functions.some(
    ({ name }) => exported(name) && name.toLowerCase() === stem,
  );

const portRank = { repo: 0, peer: 1, client: 1, capability: 2 };
const portKinds = new Set(Object.keys(portRank));

function dependencyReports(from, to, specifier, file, report) {
  if (from.layer === "app" && from.capability && to.service)
    report("GO_CAPABILITY_DIRECTION", file, specifier);
  if (from.layer === "infra" && to.service)
    report("GO_INFRA_SERVICE", file, specifier);
  // ADR-0004: scenarios and infrastructure reach a capability through a port.
  if ((from.service || from.layer === "infra") && to.capability)
    report("GO_CAPABILITY_IMPORT", file, specifier);
  // A kind may name a type of a lower kind, in one direction only.
  if (
    from.port &&
    to.port &&
    (from.module !== to.module ||
      (from.port !== to.port && portRank[from.port] <= portRank[to.port]))
  )
    report("GO_PORT_IMPORT", file, specifier);
}

// Files under app/ports/<kind>/** of a module.
function inPorts(file) {
  const parts = inEngine(file).split("/");
  return (
    parts[0] === "modules" &&
    parts[2] === "app" &&
    parts[3] === "ports" &&
    parts.length > 5
  );
}

function signatureTypes(tokens, items) {
  return items.map(([at, to]) =>
    tokens
      .slice(at, to)
      .map(({ value }) => value)
      .join(""),
  );
}

function portReports(file, tokens, report) {
  if (!inPorts(file)) return;
  for (const { name, at } of typeSpecs(tokens)) {
    if (
      /(?:Key|Lookup|Claim|Proof|Filter|Query|Command|Request|Response|Outcome)$/u.test(
        name,
      )
    )
      report(
        "GO_PORT_NAME",
        file,
        `Port type ${name} ends in a reserved suffix`,
      );
    let open = afterTypeParameters(tokens, at + 1);
    if (tokens[open]?.value === "=") open++;
    if (tokens[open]?.value !== "interface") continue;
    const end = closing(tokens, open + 1);
    for (const [at, to] of statements(tokens, open + 2, end)) {
      if (tokens[at + 1]?.value !== "(") continue;
      const method = tokens[at].value;
      const close = closing(tokens, at + 1);
      const inputs = signatureTypes(
        tokens,
        listed(tokens, at + 2, close, true),
      ).filter(
        (type) => type !== "context.Context" && !type.startsWith("func("),
      );
      if (inputs.length > 1)
        report(
          "GO_PORT_METHOD",
          file,
          `${name}.${method} takes ${inputs.length} values: give it one struct ${method}Params`,
        );
      const results = signatureTypes(
        tokens,
        answered(tokens, close + 1, to, true),
      ).filter((type) => type !== "error");
      if (results.length < 2) continue;
      const [value, stop] = results;
      if (
        results.length === 2 &&
        ((value === "<-chantime.Time" &&
          ["func()", "func()bool"].includes(stop)) ||
          (value === "context.Context" && stop === "context.CancelFunc"))
      )
        continue;
      report(
        "GO_PORT_METHOD",
        file,
        `${name}.${method} returns ${results.length} values: give it one result besides error`,
      );
    }
  }
}

// ADR-0002: a type of the domain that New or Rehydrate of its file makes is the
// entity of the package. Its fields are private, so it changes only by its own
// methods. A NewRecord or another named one may make a row, which stays open.
function entityReports(file, tokens, report) {
  if (!/\/domain\/[^/]+\/[^/]+$/u.test(file)) return;
  const made = new Set();
  for (const { name, receiver, results } of declarations(tokens).functions)
    if (!receiver && ["New", "Rehydrate"].includes(name))
      for (let k = results[0]; k < results[1]; k++)
        if (tokens[k].kind === "identifier" && tokens[k - 1]?.value !== ".")
          made.add(tokens[k].value);
  for (const { name, at } of typeSpecs(tokens)) {
    const open = afterTypeParameters(tokens, at + 1);
    if (!made.has(name) || tokens[open]?.value !== "struct") continue;
    const end = closing(tokens, open + 1);
    for (let k = open + 2; k < end; k++) {
      if (openers.has(tokens[k].value)) k = closing(tokens, k);
      else if (k === open + 2 || boundary(tokens, k)) {
        // An embedded *Owner or pkg.Owner is a field named Owner.
        const embedded = tokens[k].value === "*" ? k + 1 : k;
        const names = [
          tokens[embedded + 1]?.value === "." ? embedded + 2 : embedded,
        ];
        while (tokens[names.at(-1) + 1]?.value === ",")
          names.push(names.at(-1) + 2);
        for (const at of names)
          if (/^\p{Lu}/u.test(tokens[at].value))
            report(
              `${name}.${tokens[at].value} is an open field of an entity: make it private and give a getter or a method`,
            );
      }
    }
  }
}

// A row is identified by code, file and detail, so a repeated detail takes an
// ordinal: each occurrence keeps its own row and no line number is stored.
function numbered(code, file, report) {
  const seen = new Map();
  return (detail) => {
    const count = (seen.get(detail) ?? 0) + 1;
    seen.set(detail, count);
    report(code, file, count === 1 ? detail : `${detail} #${count}`);
  };
}

// Every function body in a file, declarations and literals, with the name of
// the enclosing declaration.
function functionBodies(tokens, functions) {
  const declared = functions.map((fn) => ({
    at: fn.at,
    body: fn.body,
    name: fn.receiver
      ? `${receiverType(tokens, fn.receiver)}.${fn.name}`
      : fn.name,
  }));
  const starts = new Set(declared.map(({ at }) => at));
  const enclosing = (index) =>
    declared.find(({ body }) => body && index >= body[0] && index < body[1])
      ?.name ?? "package scope";
  const literals = [];
  for (let i = 0; i < tokens.length; i++) {
    if (
      tokens[i].kind !== "identifier" ||
      tokens[i].value !== "func" ||
      starts.has(i) ||
      tokens[i + 1]?.value !== "("
    )
      continue;
    const sig = signature(tokens, closing(tokens, i + 1) + 1);
    if (sig.body !== -1)
      literals.push({
        body: [sig.body + 1, sig.next - 1],
        name: enclosing(i),
      });
  }
  return { declared, literals, enclosing };
}

// `errors.New("<literal>")` and nothing else.
function sentinel(values, errorsName) {
  const [pkg, dot, name, open, literal, ...rest] = values;
  return (
    pkg?.value === errorsName &&
    dot?.value === "." &&
    name?.value === "New" &&
    open?.value === "(" &&
    literal?.kind === "string" &&
    [")", ",)"].includes(rest.map(({ value }) => value).join(""))
  );
}

// Split a token range at its top-level occurrences of one punctuation.
function splitAt(range, separator) {
  const parts = [[]];
  let depth = 0;
  for (const token of range) {
    if (token.kind === "punctuation") {
      if (openers.has(token.value)) depth++;
      else if (closers.has(token.value)) depth--;
      else if (token.value === separator && !depth) {
        parts.push([]);
        continue;
      }
    }
    parts.at(-1).push(token);
  }
  return parts;
}

// Names of package-level variables that are not sentinel errors.
function variableNames(tokens, errorsName) {
  const found = [];
  const inspect = (spec) => {
    if (spec.at(-1)?.value === ";") spec = spec.slice(0, -1);
    if (!spec.length) return;
    // Only the first `=` assigns; a later one belongs to the initializer.
    const [declared] = splitAt(spec, "=");
    const names = [spec[0].value];
    for (let k = 1; spec[k]?.value === ","; k += 2)
      names.push(spec[k + 1]?.value);
    const values = splitAt(spec.slice(declared.length + 1), ",");
    names.forEach((name, index) => {
      if (!sentinel(values[index] ?? [], errorsName)) found.push(name);
    });
  };
  let depth = 0;
  for (let i = 0; i < tokens.length; i++) {
    const token = tokens[i];
    if (token.kind === "punctuation") {
      if (openers.has(token.value)) depth++;
      else if (closers.has(token.value)) depth--;
      continue;
    }
    if (depth || token.value !== "var") continue;
    const block = tokens[i + 1]?.value === "(";
    let start = i + (block ? 2 : 1);
    const end = block ? closing(tokens, i + 1) : tokens.length;
    let inner = 0;
    let k = start;
    for (; k < end; k++) {
      if (k > start && !inner && boundary(tokens, k)) {
        inspect(tokens.slice(start, k));
        start = k;
        if (!block) break;
      }
      if (tokens[k].kind !== "punctuation") continue;
      if (openers.has(tokens[k].value)) inner++;
      else if (closers.has(tokens[k].value)) inner--;
    }
    if (block || k === end) inspect(tokens.slice(start, k));
    i = block ? end : k - 1;
  }
  return found;
}

function portShapeReports(file, tokens, functions, errorsName, report) {
  const row = numbered("GO_PORT_SHAPE", file, report);
  const bodies = functionBodies(tokens, functions);
  for (const { name } of bodies.declared) row(`Function ${name}`);
  for (const { name } of bodies.literals) row(`Function literal in ${name}`);
  for (const name of variableNames(tokens, errorsName)) row(`Variable ${name}`);
}

// Whether a struct tag literal carries a json key.
function jsonTag(literal) {
  const pair = /\s*([^\s:"]+):"(?:[^"\\]|\\.)*"/uy;
  const tag = unquote(literal);
  for (let match; (match = pair.exec(tag));)
    if (match[1] === "json") return true;
  return false;
}

function formatReports(file, tokens, dependencies, report) {
  if (dependencies.some(({ specifier }) => specifier === "encoding/json"))
    report("GO_APP_FORMAT", file, "Imports encoding/json");
  for (let i = 0; i < tokens.length; i++) {
    if (tokens[i].value !== "struct" || tokens[i + 1]?.value !== "{") continue;
    // Inside a struct type the only string literals are field tags.
    if (
      tokens
        .slice(i + 2, closing(tokens, i + 1))
        .some(({ kind, value }) => kind === "string" && jsonTag(value))
    ) {
      report("GO_APP_FORMAT", file, "Struct tag with a json: key");
      return;
    }
  }
}

// The first token of the operand whose selector dot is at `dot`.
function operandStart(tokens, dot) {
  let k = dot - 1;
  while (k >= 0) {
    if ([")", "]"].includes(tokens[k].value)) {
      for (let depth = 0; k >= 0; k--) {
        if (tokens[k].kind !== "punctuation") continue;
        if (closers.has(tokens[k].value)) depth++;
        else if (openers.has(tokens[k].value) && !--depth) break;
      }
      const before = tokens[k - 1];
      if (
        before?.value === "." ||
        [")", "]"].includes(before?.value) ||
        (before?.kind === "identifier" && !goKeywords.has(before.value))
      ) {
        k -= before.value === "." ? 2 : 1;
        continue;
      }
      return k;
    }
    if (tokens[k - 1]?.value !== ".") return k;
    k -= 2;
  }
  return 0;
}

// Whether a token range is exactly one `<receiver>.Error()` call.
function errorCall(tokens, start, end) {
  return (
    end - start > 4 &&
    tokens
      .slice(end - 4, end)
      .map(({ value }) => value)
      .join("") === ".Error()" &&
    operandStart(tokens, end - 4) === start
  );
}

// The comparison that holds the operand at [start, end), or null.
function comparison(tokens, start, end) {
  const value = (k) => tokens[k]?.value;
  const wide = (k) =>
    ["=", "!", "<", ">"].includes(value(k)) && value(k + 1) === "="
      ? `${value(k)}=`
      : null;
  const ordered = (k) => (["<", ">"].includes(value(k)) ? value(k) : null);
  const after = wide(end) ?? ordered(end);
  if (after) return { operator: after, other: tokens[end + after.length] };
  const before = wide(start - 2) ?? ordered(start - 1);
  return before
    ? { operator: before, other: tokens[start - 1 - before.length] }
    : null;
}

// The brace that opens the body of the statement whose keyword is at `k`.
function bodyBrace(tokens, k) {
  let j = k + 1;
  for (let depth = 0; j < tokens.length; j++) {
    const value = tokens[j].kind === "punctuation" ? tokens[j].value : "";
    if (value === "(" || value === "[") depth++;
    else if (value === ")" || value === "]") depth--;
    else if (value === "{" && !depth) break;
  }
  return j;
}

// Error texts that steer control flow: compared, switched on, or stored by the
// if or switch header and then compared or switched on inside that statement.
function errorTextReports(file, tokens, functions, report) {
  const row = numbered("GO_ERROR_TEXT", file, report);
  const { enclosing } = functionBodies(tokens, functions);
  const text = (start, end) =>
    tokens
      .slice(start, end)
      .map(({ value }) => value)
      .join("");
  const compared = (subject, found, index) =>
    row(
      `${subject} ${found.operator}${found.other?.kind === "string" ? ` ${found.other.value}` : ""} in ${enclosing(index)}`,
    );
  for (let i = 0; i < tokens.length; i++) {
    const value = tokens[i].value;
    if (value === "." && tokens[i + 1]?.value === "Error") {
      if (tokens[i + 2]?.value !== "(" || tokens[i + 3]?.value !== ")")
        continue;
      const start = operandStart(tokens, i);
      const found = comparison(tokens, start, i + 4);
      if (found) compared(text(start, i + 4), found, i);
      continue;
    }
    if (tokens[i].kind !== "identifier" || !["if", "switch"].includes(value))
      continue;
    const brace = bodyBrace(tokens, i);
    const header = splitAt(tokens.slice(i + 1, brace), ";");
    const subjectStart = brace - header.at(-1).length;
    if (value === "switch" && errorCall(tokens, subjectStart, brace))
      row(`switch ${text(subjectStart, brace)} in ${enclosing(i)}`);
    if (header.length < 2) continue;
    const init = header[0];
    const define = init.findIndex(
      (token, k) => token.value === ":" && init[k + 1]?.value === "=",
    );
    if (define === -1) continue;
    const names = splitAt(init.slice(0, define), ",");
    let at = i + 1 + define + 2;
    const stored = new Map();
    splitAt(init.slice(define + 2), ",").forEach((part, index) => {
      if (errorCall(tokens, at, at + part.length))
        stored.set(names[index]?.[0]?.value, text(at, at + part.length));
      at += part.length + 1;
    });
    if (!stored.size) continue;
    // The variable lives through the whole else chain.
    let end = closing(tokens, brace);
    while (tokens[end + 1]?.value === "else")
      end = closing(
        tokens,
        tokens[end + 2]?.value === "if" ? bodyBrace(tokens, end + 2) : end + 2,
      );
    for (let k = i + 1 + init.length + 1; k < end; k++) {
      const call = stored.get(tokens[k].value);
      if (!call || tokens[k - 1].value === ".") continue;
      const found = comparison(tokens, k, k + 1);
      if (found) compared(call, found, k);
      else if (
        tokens[k + 1]?.value === "{" &&
        (tokens[k - 1].value === "switch" || tokens[k - 1].value === ";")
      )
        row(`switch ${call} in ${enclosing(k)}`);
    }
  }
}

// errors.New inside a function body or literal: an error value without one
// package-level owner.
function errorInlineReports(file, tokens, functions, errorsName, report) {
  const row = numbered("GO_ERROR_INLINE", file, report);
  const bodies = functionBodies(tokens, functions);
  const ranges = [...bodies.declared, ...bodies.literals].flatMap(({ body }) =>
    body ? [body] : [],
  );
  // A dot import calls New without the package name.
  const call =
    errorsName === "." ? ["New", "("] : [errorsName, ".", "New", "("];
  for (let i = 0; i < tokens.length; i++) {
    if (
      call.some((value, k) => tokens[i + k]?.value !== value) ||
      [".", "func", "type"].includes(tokens[i - 1]?.value) ||
      !ranges.some(([start, end]) => i >= start && i < end)
    )
      continue;
    const argument = tokens[i + call.length];
    const literal =
      argument?.kind === "string" &&
      [")", ","].includes(tokens[i + call.length + 1]?.value);
    row(
      literal
        ? `errors.New(${argument.value})`
        : `errors.New in ${bodies.enclosing(i)}`,
    );
  }
}

const clockType = "func()time.Time";

// What a type comes down to, past pointers, slices, maps and the names it goes
// by in this module, or none for a name of another module.
function definition(named, file, from, to, seen = new Set()) {
  const { tokens, dependencies } = file;
  for (;;) {
    const word = tokens[from]?.value;
    if (word === "(" && closing(tokens, from) === to - 1) {
      from++;
      to--;
    } else if (word === "*" || word === "." || word === "map") from++;
    else if (word === "[") from = closing(tokens, from) + 1;
    else break;
  }
  if (from >= to) return undefined;
  const own = { file, from, to, word: tokens[from].value };
  if (own.word === "func" || own.word === "struct") return own;
  if (tokens[from].kind !== "identifier") return undefined;
  const qualified = tokens[from + 1]?.value === ".";
  const specifier =
    qualified &&
    dependencies.find(({ alias }) => alias === own.word)?.specifier;
  if (qualified && !specifier?.startsWith(`${modulePath}/`)) return undefined;
  const key = qualified
    ? `${specifier.slice(modulePath.length + 1)} ${tokens[from + 2]?.value}`
    : `${path.posix.dirname(file.name)} ${own.word}`;
  const spec = named.get(key);
  if (!spec || seen.has(key)) return undefined;
  return definition(named, spec.file, ...spec.type, seen.add(key));
}

// The signature of a type that comes down to a function.
function functionType(named, file, from, to) {
  const found = definition(named, file, from, to);
  if (found?.word !== "func") return undefined;
  return signatureTypes(found.file.tokens, [[found.from, found.to]])[0];
}

// The fields of a struct that hold a function, by their names. Now holds the
// clock.
function functionFields(named, file, type) {
  const { tokens } = file;
  const end = closing(tokens, type + 1);
  return statements(tokens, type + 2, end).flatMap(([start, stop]) => {
    const to = tokens[stop - 1].kind === "string" ? stop - 1 : stop;
    const embedded = to - start === 1 || tokens[start + 1].value === ".";
    const fields = [embedded && to - start > 1 ? start + 2 : start];
    while (tokens[fields.at(-1) + 1]?.value === ",")
      fields.push(fields.at(-1) + 2);
    const held = embedded ? start : fields.at(-1) + 1;
    const signature = functionType(named, file, held, to);
    return fields
      .map((k) => tokens[k].value)
      .filter(
        (name) => signature && !(name === "Now" && signature === clockType),
      );
  });
}

// Every type declared in the given files, by its directory and its name.
function declaredTypes(files) {
  const named = new Map();
  for (const file of files) {
    for (const { name, at } of typeSpecs(file.tokens)) {
      let from = afterTypeParameters(file.tokens, at + 1);
      if (file.tokens[from]?.value === "=") from++;
      let to = from + 1;
      while (to < file.tokens.length && !boundary(file.tokens, to)) {
        if (openers.has(file.tokens[to - 1].value))
          to = closing(file.tokens, to - 1);
        to++;
      }
      named.set(`${path.posix.dirname(file.name)} ${name}`, {
        file,
        type: [from, to],
      });
    }
  }
  return named;
}

// A dependency written as a function belongs behind a port: neither a function
// that makes an owner nor a field that composition fills takes one, however its
// type is spelled. Only the clock stays a function. A function that one call
// gets, in its arguments or its Params, runs under the lock or the transaction
// which that call holds, and For makes a view that lives no longer than that.
function functionDependencyReports(named, file, add) {
  const { tokens } = file;
  const owner = !inPorts(file.name);
  const report = (detail) =>
    add("GO_FUNCTION_DEPENDENCY", file.name, `${detail}: give it a port`);
  for (const { name, at } of typeSpecs(tokens)) {
    const deps = name.endsWith("Deps");
    if (!deps && !(owner && upper(name) && !callValue.test(name))) continue;
    let type = afterTypeParameters(tokens, at + 1);
    if (tokens[type]?.value === "=") type++;
    if (tokens[type]?.value !== "struct") continue;
    for (const field of functionFields(named, file, type))
      if (deps || upper(field)) report(`${name}.${field} is a function`);
  }
  if (!owner) return;
  for (const { name, receiver, params } of declarations(tokens).functions) {
    if (receiver || !upper(name) || name === "For") continue;
    for (const [from, to] of listed(tokens, ...params, true)) {
      const signature = functionType(named, file, from, to);
      if (signature && signature !== clockType)
        report(`${name} takes the function ${signature}`);
      // What its Params hold is otherwise taken for the argument of one call.
      const given =
        callValue.test(tokens[to - 1].value) &&
        definition(named, file, from, to);
      if (given?.word === "struct")
        for (const field of functionFields(named, given.file, given.from))
          report(`${name} takes the function ${field} of its parameters`);
    }
  }
}

const upper = (name) => /^\p{Lu}/u.test(name);
const callValue = /(?:Command|Query|Params|Result)$/u;

// ADR-0004 source rules for one production module file.
function moduleReports(file, tokens, functions, dependencies, report) {
  const errorsName = dependencies.find(
    ({ specifier }) => specifier === "errors",
  )?.alias;
  if (inPorts(file))
    portShapeReports(file, tokens, functions, errorsName, report);
  if (inEngine(file).split("/")[2] === "app")
    formatReports(file, tokens, dependencies, report);
  errorTextReports(file, tokens, functions, report);
  if (errorsName)
    errorInlineReports(file, tokens, functions, errorsName, report);
}

// Inspect type declarations, including grouped and generic aliases. The lexer
// removes comments/literals. Bracket/brace depth excludes nested struct fields
// and function-local declarations; no Go type checking or alias-chain resolution.
function aliasReports(file, tokens, dependencies, report) {
  const directory = path.posix.dirname(file);
  const imported = new Map(
    dependencies.map(({ alias, specifier }) => [alias, specifier]),
  );
  function inspect(index) {
    const left = tokens[index];
    if (left?.kind !== "identifier") return;
    let next = index + 1;
    if (tokens[next]?.value === "[") {
      let depth = 0;
      do {
        if (tokens[next]?.value === "[") depth++;
        if (tokens[next]?.value === "]") depth--;
        next++;
      } while (next < tokens.length && depth);
    }
    if (tokens[next]?.value !== "=") return;
    const right = tokens[next + 1];
    if (right?.kind !== "identifier") return;
    const qualified = tokens[next + 2]?.value === ".";
    const rightName = qualified ? tokens[next + 3]?.value : right.value;
    const leftDTO = dtoPattern.exec(left.value);
    const rightDTO = dtoPattern.exec(rightName ?? "");
    if (!leftDTO || !rightDTO) return;
    const specifier = qualified ? imported.get(right.value) : null;
    const target = specifier?.startsWith(`${modulePath}/`)
      ? specifier.slice(modulePath.length + 1)
      : null;
    // A local import is a different package owner, even within the same layer
    // or when operation prefixes match. Explicit mapping keeps that boundary.
    const crossOwner = target && target !== directory;
    if (leftDTO[1] !== rightDTO[1] || crossOwner)
      report(
        "GO_DTO_ALIAS",
        file,
        `DTO alias ${left.value} = ${qualified ? `${right.value}.` : ""}${rightName}`,
      );
  }
  let braces = 0;
  for (let i = 0; i < tokens.length; i++) {
    const value = tokens[i].value;
    if (value === "{") braces++;
    if (value === "}") braces--;
    if (braces || value !== "type" || tokens[i].kind !== "identifier") continue;
    if (tokens[i + 1]?.value !== "(") inspect(i + 1);
    else {
      let parens = 1,
        brackets = 0,
        nestedBraces = 0;
      for (let j = i + 2; j < tokens.length && parens; j++) {
        const part = tokens[j].value;
        if (parens === 1 && !brackets && !nestedBraces) inspect(j);
        if (part === "(") parens++;
        if (part === ")") parens--;
        if (part === "[") brackets++;
        if (part === "]") brackets--;
        if (part === "{") nestedBraces++;
        if (part === "}") nestedBraces--;
      }
    }
  }
}

// ADR-0004 section 5: a contract holds no concrete service or capability, and
// what a neighbor can reach through it names only contract and kernel types.
// Rows keep the file and the import path that brings the type in.
const exported = (name) => /^\p{Lu}/u.test(name);

// Specs of the statements between two token indexes, one per Go statement.
function statements(tokens, start, end) {
  const found = [];
  let depth = 0;
  let from = start;
  const close = (to) => {
    let spec = tokens
      .slice(from, to)
      .map((token, k) => ({ token, k: from + k }));
    if (spec.at(-1)?.token.value === ";") spec = spec.slice(0, -1);
    if (spec.length) found.push([spec[0].k, spec.at(-1).k + 1]);
    from = to;
  };
  for (let k = start; k < end; k++) {
    if (k > from && !depth && boundary(tokens, k)) close(k);
    if (tokens[k].kind !== "punctuation") continue;
    if (openers.has(tokens[k].value)) depth++;
    else if (closers.has(tokens[k].value)) depth--;
  }
  close(end);
  return found;
}

// Every top-level spec introduced by one keyword, grouped or single.
function specs(tokens, keyword) {
  const found = [];
  let depth = 0;
  for (let i = 0; i < tokens.length; i++) {
    const token = tokens[i];
    if (token.kind === "punctuation") {
      if (openers.has(token.value)) depth++;
      else if (closers.has(token.value)) depth--;
      continue;
    }
    if (depth || token.kind !== "identifier" || token.value !== keyword)
      continue;
    if (tokens[i + 1]?.value === "(") {
      const end = closing(tokens, i + 1);
      found.push(...statements(tokens, i + 2, end));
      i = end;
      continue;
    }
    let inner = 0;
    let j = i + 2;
    for (; j < tokens.length; j++) {
      if (!inner && (tokens[j].value === ";" || boundary(tokens, j))) break;
      if (tokens[j].kind !== "punctuation") continue;
      if (openers.has(tokens[j].value)) inner++;
      else if (closers.has(tokens[j].value)) inner--;
    }
    found.push([i + 1, j]);
    i = j - 1;
  }
  return found;
}

// A service or capability is a struct that an exported function of its package
// builds, that is called a Service, or that has exported methods and is handed
// out by nothing, so that composition writes it as a literal. A handle that a
// method issues, or that a value without methods carries, is none of these, and
// neither is an error.
function assembled(files) {
  const structs = new Set();
  const built = new Set();
  const issued = new Set();
  const behaves = new Set();
  const failures = new Set();
  const carried = new Map();
  for (const { tokens } of files) {
    for (const [start, end] of specs(tokens, "type")) {
      const name = tokens[start].value;
      if (
        tokens.slice(start + 1, end).some(({ value }) => value === "struct")
      ) {
        structs.add(name);
        if (name.endsWith("Service")) built.add(name);
        if (exported(name) && !name.endsWith("Deps"))
          carried.set(name, tokens.slice(start + 2, end));
      }
    }
    for (const fn of declarations(tokens).functions) {
      if (fn.receiver) {
        const owner = receiverType(tokens, fn.receiver);
        if (fn.name === "Error") failures.add(owner);
        else if (exported(fn.name)) behaves.add(owner);
      }
      const out = !fn.receiver && exported(fn.name) ? built : issued;
      for (let k = fn.results[0]; k < fn.results[1]; k++)
        if (tokens[k - 1]?.value !== ".") out.add(tokens[k].value);
    }
  }
  for (const [name, fields] of carried)
    if (!behaves.has(name)) for (const { value } of fields) issued.add(value);
  return new Set(
    [...structs].filter(
      (name) =>
        !failures.has(name) &&
        (built.has(name) || (behaves.has(name) && !issued.has(name))),
    ),
  );
}

// Holding: any mention of a concrete service or capability type, except the
// typed-nil comparison a constructor needs to keep refusing a nil one.
function heldTypes({ tokens, imported }, concrete, report) {
  for (let k = 0; k + 2 < tokens.length; k++) {
    if (tokens[k].kind !== "identifier" || tokens[k + 1].value !== ".")
      continue;
    const target = imported.get(tokens[k].value);
    if (!concrete.get(target?.directory)?.has(tokens[k + 2].value)) continue;
    const around = (from, to) =>
      tokens
        .slice(from, to)
        .map(({ value }) => value)
        .join(" ");
    if (around(k - 2, k) === "( *" && around(k + 3, k + 7) === ") ( nil )")
      continue;
    report(target.specifier);
  }
}

// What one file imports, each local package described by its directory and by
// what `describe` adds for it.
function localImports({ dependencies }, describe) {
  return new Map(
    dependencies.map(({ alias, specifier }) => {
      const directory = specifier.startsWith(`${modulePath}/`)
        ? specifier.slice(modulePath.length + 1)
        : null;
      return [
        alias,
        {
          specifier,
          directory,
          ...describe(directory ? classify(directory) : {}),
        },
      ];
    }),
  );
}

const typeWords = new Set(["chan", "func", "interface", "map", "struct"]);

// The types of one parameter or result list, without the names in it: a list
// names all of its values or none, and `a, b T` spells one type for both. With
// `each` that type is given once for every value.
function listed(tokens, start, end, each = false) {
  const items = [];
  let depth = 0;
  let from = start;
  for (let k = start; k <= end; k++) {
    if (k === end || (!depth && tokens[k].value === ",")) {
      if (k > from) items.push([from, k]);
      from = k + 1;
    } else if (tokens[k].kind === "punctuation") {
      if (openers.has(tokens[k].value)) depth++;
      else if (closers.has(tokens[k].value)) depth--;
    }
  }
  const names = ([at, to]) => {
    const next = tokens[at + 1]?.value;
    return (
      to - at > 1 &&
      tokens[at].kind === "identifier" &&
      !typeWords.has(tokens[at].value) &&
      (next !== "." || tokens[at + 2].value === ".") &&
      (next !== "[" || closing(tokens, at + 1) !== to - 1)
    );
  };
  if (!items.some(names)) return items;
  const typed = ([at, to]) => [at + 1, to];
  if (!each) return items.filter(names).map(typed);
  return items.map((_, k) => typed(items.slice(k).find(names)));
}

// The types a signature answers, in parentheses or bare.
function answered(tokens, start, end, each = false) {
  if (tokens[start]?.value === "(" && closing(tokens, start) === end - 1)
    return listed(tokens, start + 1, end - 1, each);
  return end > start ? [[start, end]] : [];
}

// Publishing: walk what a caller can reach from the declarations of one package
// that `start` names, following its own unexported types. An unexported
// interface a parameter takes is the private interface the ADR asks for. Every
// qualified name of an import that `forbidden` refuses goes to `report`. With
// `answers` a method gives only its results, and one of an exported type is a
// start of its own.
function publishedTypes(
  files,
  start,
  forbidden,
  report,
  answers = false,
  onFunction,
) {
  const fields = [];
  const types = new Map();
  const methods = new Map();
  const functions = [];
  for (const file of files) {
    const { tokens } = file;
    for (const [start, end] of specs(tokens, "type")) {
      const name = tokens[start].value;
      const from = tokens[start + 1]?.value === "=" ? start + 2 : start + 1;
      types.set(name, { file, from, end });
    }
    for (const fn of declarations(tokens).functions) {
      const entry = { file, fn };
      if (!fn.receiver) {
        if (exported(fn.name)) functions.push(entry);
        continue;
      }
      const owner = receiverType(tokens, fn.receiver);
      methods.set(owner, [...(methods.get(owner) ?? []), entry]);
    }
  }
  const followed = new Set();
  function signatureOf({ file, fn }) {
    const open = fn.params[0] - 1;
    if (file.tokens[open - 1]?.value === "]") {
      let k = fn.at;
      while (k < open && file.tokens[k].value !== "[") k++;
      walk(file, k, open, false);
    }
    for (const type of listed(file.tokens, ...fn.params))
      walk(file, ...type, false);
    resultsOf({ file, fn });
  }
  function resultsOf({ file, fn }) {
    for (const type of answered(file.tokens, ...fn.results))
      walk(file, ...type, true);
  }
  function follow(name, handedOut) {
    const key = `${name} ${handedOut}`;
    const type = types.get(name);
    if (!type || followed.has(key)) return;
    if (
      !exported(name) &&
      !handedOut &&
      type.file.tokens[type.from]?.value === "interface"
    )
      return;
    followed.add(key);
    walk(type.file, type.from, type.end, handedOut);
    if (answers && exported(name)) return;
    for (const method of methods.get(name) ?? [])
      if (exported(method.fn.name)) (answers ? resultsOf : signatureOf)(method);
    // Visit each field path independently, with a guard against recursive types.
    if (onFunction) followed.delete(key);
  }
  function walk(file, start, end, handedOut) {
    const { tokens, imported } = file;
    for (let k = start; k < end; k++) {
      const { value, kind } = tokens[k];
      if (kind !== "identifier") continue;
      if (
        (value === "struct" || value === "interface") &&
        tokens[k + 1]?.value === "{"
      ) {
        const close = closing(tokens, k + 1);
        for (const spec of statements(tokens, k + 2, close))
          (value === "struct" ? field : member)(file, ...spec, handedOut);
        k = close;
      } else if (value === "func" && tokens[k + 1]?.value === "(") {
        onFunction?.(fields.join("."));
        const close = closing(tokens, k + 1);
        for (const type of listed(tokens, k + 2, close))
          walk(file, ...type, handedOut);
        k = close;
        if (tokens[k + 1]?.value !== "(") continue;
        k = closing(tokens, k + 1);
        for (const type of listed(tokens, close + 2, k))
          walk(file, ...type, handedOut);
      } else if (tokens[k + 1]?.value === "." && imported.has(value)) {
        const target = imported.get(value);
        if (forbidden(target)) report(file.name, target, tokens[k + 2].value);
        k += 2;
      } else if (tokens[k - 1]?.value !== "." || tokens[k - 2]?.value === ".")
        follow(value, handedOut);
    }
  }
  // An embedded field promotes what it holds whatever its own name is.
  function embeds(tokens, start, end) {
    return (
      tokens[start].value === "*" ||
      end - start === 1 ||
      tokens[start + 1].value === "." ||
      (tokens[start + 1].value === "[" &&
        closing(tokens, start + 1) === end - 1)
    );
  }
  // A function has no fields to promote: embedded, it is a field of its own name.
  function functionType(name, seen = new Set()) {
    const type = types.get(name);
    if (!type || seen.has(name)) return false;
    const { tokens } = type.file;
    if (tokens[type.from]?.value === "func") return true;
    return (
      type.end - type.from === 1 &&
      functionType(tokens[type.from].value, seen.add(name))
    );
  }
  function field(file, start, end, handedOut) {
    const { tokens } = file;
    if (tokens[end - 1].kind === "string") end--;
    if (embeds(tokens, start, end)) {
      const { value } = tokens[tokens[start].value === "*" ? start + 1 : start];
      const named = exported(value) && functionType(value);
      if (named) fields.push(value);
      walk(file, start, end, handedOut);
      if (named) fields.pop();
      return;
    }
    let k = start;
    let shown = exported(tokens[k].value);
    while (tokens[k + 1]?.value === ",") {
      k += 2;
      shown ||= exported(tokens[k].value);
    }
    if (!shown) return;
    if (!onFunction) return walk(file, k + 1, end, handedOut);
    for (let at = start; at <= k; at += 2) {
      if (!exported(tokens[at].value)) continue;
      fields.push(tokens[at].value);
      walk(file, k + 1, end, handedOut);
      fields.pop();
    }
  }
  function member(file, start, end, handedOut) {
    const { tokens } = file;
    if (tokens[start + 1]?.value !== "(") walk(file, start, end, handedOut);
    else if (exported(tokens[start].value)) {
      const close = closing(tokens, start + 1);
      for (const type of listed(tokens, start + 2, close))
        walk(file, ...type, false);
      for (const type of answered(tokens, close + 1, end))
        walk(file, ...type, true);
    }
  }
  // Without a declared type the initializer decides it. A value that starts
  // with a name of an internal package counts, whatever the call returns: name
  // the type or convert the value to publish it.
  function initializers(file, start, end) {
    const { tokens, imported } = file;
    let fresh = true;
    let depth = 0;
    for (let k = start; k < end; k++) {
      const { value, kind } = tokens[k];
      if (!depth && value === ",") fresh = true;
      else if (fresh && kind === "identifier") {
        const target = tokens[k + 1]?.value === "." && imported.get(value);
        if (target && forbidden(target))
          report(file.name, target, tokens[k + 2].value);
        fresh = false;
      } else if (fresh && value === "[") {
        k = closing(tokens, k);
        continue;
      }
      if (kind !== "punctuation" || (fresh && value === "(")) continue;
      if (openers.has(value)) depth++;
      else if (closers.has(value)) depth = Math.max(0, depth - 1);
    }
  }
  // Every start of what an adapter answers, each walked afresh: its exported
  // functions and values, the exported methods of its exported types, and what
  // such a type embeds or renames, whose methods it has as its own.
  function answersOf(root) {
    const at = (name, run) => {
      followed.clear();
      root(name);
      run();
    };
    for (const entry of functions) at(entry.fn.name, () => resultsOf(entry));
    shownValues(files, (name, file, type, [start, end]) =>
      at(name, () => {
        const { tokens } = file;
        if (type) return walk(file, ...type, true);
        if (tokens[start].value !== "func")
          return initializers(file, start, end);
        const open = closing(tokens, start + 1) + 1;
        const { body, next } = signature(tokens, open);
        for (const range of answered(tokens, open, body === -1 ? next : body))
          walk(file, ...range, true);
      }),
    );
    for (const [name, { file, from, end }] of types) {
      if (!exported(name)) continue;
      const { tokens } = file;
      for (const method of methods.get(name) ?? [])
        if (exported(method.fn.name))
          at(`${name}.${method.fn.name}`, () => resultsOf(method));
      if (tokens[from - 1].value === "=")
        at(name, () => walk(file, from, end, true));
      else if (tokens[from].value === "struct")
        for (let [k, to] of statements(tokens, from + 2, end - 1)) {
          if (tokens[to - 1].kind === "string") to--;
          if (embeds(tokens, k, to)) at(name, () => walk(file, k, to, true));
        }
    }
  }
  start({
    types,
    functions,
    follow,
    signatureOf,
    walk,
    initializers,
    answersOf,
  });
}

// Everything a contract package exports.
function contractRoots(
  files,
  { types, functions, follow, signatureOf, walk, initializers },
) {
  for (const name of types.keys()) if (exported(name)) follow(name, true);
  for (const root of functions) signatureOf(root);
  shownValues(files, (_name, file, type, values) => {
    if (type) walk(file, ...type, true);
    else initializers(file, ...values);
  });
}

// Each exported variable and constant: its declared type, or else what sets it.
function shownValues(files, use) {
  for (const file of files)
    for (const keyword of ["var", "const"])
      for (const [start, end] of specs(file.tokens, keyword)) {
        const { tokens } = file;
        let k = start;
        let shown = exported(tokens[k].value) && tokens[k].value;
        while (tokens[k + 1]?.value === ",") {
          k += 2;
          shown ||= exported(tokens[k].value) && tokens[k].value;
        }
        let to = k + 1;
        while (to < end && tokens[to].value !== "=") to++;
        if (shown)
          use(shown, file, to > k + 1 ? [k + 1, to] : null, [to + 1, end]);
      }
}

function contractReports(sources, report) {
  const packages = new Map();
  const concrete = new Map();
  for (const source of sources) {
    const directory = path.posix.dirname(source.name);
    packages.set(directory, [...(packages.get(directory) ?? []), source]);
  }
  for (const [directory, files] of packages) {
    const zone = classify(directory);
    if (zone.service || zone.capability)
      concrete.set(directory, assembled(files));
  }
  for (const [directory, files] of packages) {
    const zone = classify(directory);
    if (zone.layer !== "peers") continue;
    const seen = new Set();
    const row = (file, specifier) => {
      if (seen.has(`${file} ${specifier}`)) return;
      seen.add(`${file} ${specifier}`);
      report("GO_CONTRACT_SERVICE", file, specifier);
    };
    for (const file of files) {
      file.imported = localImports(file, (to) => ({
        internal:
          to.module === zone.module &&
          ["app", "domain", "infra"].includes(to.layer),
      }));
      heldTypes(file, concrete, (specifier) => row(file.name, specifier));
    }
    publishedTypes(
      files,
      (walker) => contractRoots(files, walker),
      (target) => target.internal,
      (file, { specifier }) => row(file, specifier),
    );
  }
}

// The exported types a caller of a use case sends or receives, whatever they are
// made of. An interface is a contract of its own and no value that is carried.
function valueRoots(files) {
  return files.flatMap((file) => {
    const { tokens } = file;
    return specs(tokens, "type").flatMap(([at]) => {
      const name = tokens[at].value;
      const start = specType(tokens, at);
      return exported(name) &&
        /(?:Command|Query|Result)$/u.test(name) &&
        tokens[start].value !== "interface"
        ? [{ file, name }]
        : [];
    });
  });
}

// ADR-0004 section 1: what a command, query or result carries is a domain type,
// so none of them reaches a type of a port, at any depth of its own package.
function portValueReports(sources, report) {
  const packages = new Map();
  for (const source of sources) {
    const directory = path.posix.dirname(source.name);
    if (!classify(directory).service) continue;
    source.imported = localImports(source, (to) => ({ port: to.ports }));
    packages.set(directory, [...(packages.get(directory) ?? []), source]);
  }
  for (const files of packages.values())
    for (const root of valueRoots(files)) {
      const seen = new Set();
      function publish(value, key = value) {
        if (seen.has(key)) return;
        seen.add(key);
        report(
          "GO_PORT_VALUE",
          root.file.name,
          `${root.name} publishes ${value}: keep facts in domain and live objects in the constructor`,
        );
      }
      publishedTypes(
        files,
        ({ follow }) => follow(root.name, true),
        (target) => target.port,
        (_file, { directory }, type) => {
          publish(
            `${path.posix.basename(directory)}.${type}`,
            `${directory} ${type}`,
          );
        },
        false,
        (field) => publish(field ? `func at ${field}` : "func"),
      );
    }
}

// ADR-0007: what a function or a method of an adapter answers is the adapter's
// own or the generated contract's, at any depth of its own package. What a
// constructor is given is composition's, so only the results are read. A row
// names the function, so an old one admits no second.
function inboundValueReports(sources, report) {
  const packages = new Map();
  for (const source of sources) {
    const directory = path.posix.dirname(source.name);
    const zone = classify(directory);
    if (!["rpc", "cli"].includes(zone.layer)) continue;
    source.imported = localImports(source, (to) => ({
      own: ["app", "domain"].includes(to.layer),
    }));
    packages.set(directory, [...(packages.get(directory) ?? []), source]);
  }
  for (const files of packages.values()) {
    const seen = new Set();
    let root;
    publishedTypes(
      files,
      ({ answersOf }) => answersOf((name) => (root = name)),
      (target) => target.own,
      (file, { directory }, type) => {
        const key = `${file} ${root} ${directory} ${type}`;
        if (seen.has(key)) return;
        seen.add(key);
        report(
          "GO_INBOUND_VALUE",
          file,
          `${root} answers ${path.posix.basename(directory)}.${type}: an adapter gives out only its own responses`,
        );
      },
      true,
    );
  }
}

function classify(directory) {
  const parts = directory.split("/");
  const own = inEngine(directory).split("/");
  if (inEngine(directory) === "cmd/farol") return { kind: "cmd" };
  if (inEngine(directory) === "cmd/launcher") return { kind: "launcher" };
  // Shared code holds no transport.
  if (
    (parts[0] === "pkg" || inside(directory, kernelRoot)) &&
    parts.includes("transport")
  )
    return { kind: "unclassified" };
  // Fixed development launcher utility; it has no application-module access.
  if (directory === "cmd/dev") return { kind: "devtool" };
  if (own[0] === "boot")
    return { kind: "boot", launcher: inEngine(directory) === "boot/launcher" };
  if (parts[0] === "pkg" && parts.length === 2) {
    // A library has the table of commands; it is no kit of this repository.
    if (parts[1] === "command") return { kind: "unclassified" };
    if (framedKits.has(parts[1])) return { kind: "framed" };
    if (directory === callKit) return { kind: "framed", calls: true };
    // It imports only kits, the standard library and the kernel domain. boot and
    // module command adapters (ADR-0003) import it; no other module layer, kit,
    // kernel or generated code does.
    if (commandKits.has(parts[1])) return { kind: "cli" };
  }
  if (parts[0] === "gen" && parts[1] === "desktop" && parts[2] === "v1")
    return { kind: "generated" };
  // What every typed contract says of a method: its name for the desktop.
  if (directory === "gen/method/v1")
    return { kind: "contract", module: "method" };
  // The typed contract of a module's inbound calls: messages and their service.
  if (
    parts[0] === "gen" &&
    modules.has(parts[1]) &&
    parts[2] === "v1" &&
    (parts.length === 3 ||
      (parts.length === 4 && parts[3] === `${parts[1]}v1connect`))
  )
    return { kind: "contract", module: parts[1] };
  if (parts[0] === "pkg" && parts[1] === "ipc") return { kind: "ipc" };
  const kernel = path.posix.relative(kernelRoot, directory).split("/");
  if (["domain", "app", "infra"].includes(kernel[0])) {
    // Invalid shapes keep their layer for import checks.
    const layout =
      (kernel[0] === "domain" && kernel.length === 2) ||
      (kernel[0] === "app" && kernel[1] === "pkg" && kernel.length === 3);
    return { kind: "kernel", layer: kernel[0], layout };
  }
  // A flat infrastructure kit is one admitted, non-catch-all word.
  if (
    parts[0] === "pkg" &&
    parts.length === 2 &&
    !["ipc", "kernel"].includes(parts[1]) &&
    !modules.has(parts[1]) &&
    words.has(parts[1]) &&
    !catchAllNames.has(parts[1])
  )
    return { kind: "kit", name: parts[1] };
  if (
    own[0] === "modules" &&
    modules.has(own[1]) &&
    (["domain", "app"].includes(own[2]) ||
      // The old place of infra/peers.
      (own[2] === "infra" && own[3] !== "peer") ||
      (own[2] === "inbound" && inboundKinds.has(own[3]) && own.length > 4))
  ) {
    // ADR-0004: ports/<kind> is the admitted port package.
    const kind = own[2] === "app" && own[3] === "ports" ? own[4] : undefined;
    const portKind = own.length === 5 && portKinds.has(kind);
    if (
      own[2] === "app" &&
      !["services", "capabilities"].includes(own[3]) &&
      !portKind
    )
      return { kind: "unclassified" };
    return {
      kind: "module",
      module: own[1],
      // Every entry into a module lies below inbound, and each kind of caller is
      // a layer of its own (ADR-0007).
      layer: own[2] === "inbound" ? own[3] : own[2],
      peer: own[2] === "infra" && own[3] === "peers",
      service: own[2] === "app" && own[3] === "services",
      ports: own[2] === "app" && own[3] === "ports",
      port: portKind ? kind : undefined,
      capability: own[2] === "app" && own[3] === "capabilities",
    };
  }
  return { kind: "unclassified" };
}

function pure(zone) {
  return (
    ["domain", "app", "peers"].includes(zone.layer) || zone.kind === "generated"
  );
}

// ADR-0002: the errors of a domain stand in domain/errors.go alone. That file
// imports no entity, so every entity may import it.
function domainErrorReports(row, file, tokens, dependencies) {
  const own = /\/modules\/[^/]+\/domain\/(.+)$/u.exec(file)?.[1];
  if (!own) return;
  if (!own.includes("/")) {
    if (!domainErrors.test(file))
      row("Only errors.go lies directly in a domain");
    for (const { specifier } of dependencies)
      if (specifier.includes("/modules/"))
        row(`errors.go imports no package of a module: ${specifier}`);
    return;
  }
  // A type that is an error: any type with the method `Error() string`.
  for (let k = 0; k + 4 < tokens.length; k++) {
    if (tokens[k].value !== "func" || tokens[k + 1].value !== "(") continue;
    // The bracket that closes the receiver: a pointer receiver has one token
    // more than a value receiver.
    let end = k + 2;
    while (end < tokens.length && tokens[end].value !== ")") end++;
    const method = [1, 2, 3, 4].map((step) => tokens[end + step]?.value);
    if (method.join(" ") === "Error ( ) string")
      row(
        `${tokens[end - 1].value} is an error of the domain: it stands in domain/errors.go`,
      );
  }
  const makers = new Set(["errors.New", "fmt.Errorf", "failure.New"]);
  let depth = 0;
  let declared = false;
  for (let k = 0; k < tokens.length; k++) {
    const { value } = tokens[k];
    if (value === "func" && depth === 0) declared = false;
    if (value === "var" && depth === 0) declared = true;
    if (["(", "{", "["].includes(value)) depth++;
    if ([")", "}", "]"].includes(value)) depth--;
    if (
      declared &&
      depth <= 1 &&
      tokens[k + 1]?.value === "=" &&
      makers.has(
        [2, 3, 4].map((step) => tokens[k + step]?.value ?? "").join(""),
      )
    ) {
      // `ErrX error = …` names the variable before its type.
      const name = value === "error" ? tokens[k - 1].value : value;
      row(`${name} is an error of the domain: it stands in domain/errors.go`);
    }
  }
}

// ADR-0002: the expressions that the kernel's predicates replace, in both
// spellings of hexadecimal, each with the function that owns the rule.
const kernelShapes = new Map(
  ["a-f0-9", "0-9a-f"].flatMap((hex) => {
    const run = (length) => `[${hex}]{${length}}`;
    return [
      [`^${run(64)}$`, "digest.Valid"],
      [
        `^${run(8)}-${run(4)}-4${run(3)}-[89ab]${run(3)}-${run(12)}$`,
        "uuid.V4",
      ],
    ];
  }),
);

function kernelCopyReports(row, tokens) {
  for (const { kind, value } of tokens) {
    const owner = kind === "string" && kernelShapes.get(unquote(value));
    if (owner)
      row(`Copy of a kernel rule: use ${owner} of ${kernelRoot}/domain`);
  }
}

// ADR-0002: the owners of the two rules that a function body spells by hand.
const identityOwner = "pkg/id";
const digestOwner = `${kernelRoot}/domain/digest`;

// Whether `alias.name(` starts at a token.
const calls = (tokens, k, alias, name) =>
  tokens[k]?.value === alias &&
  tokens[k - 1]?.value !== "." &&
  tokens[k + 1]?.value === "." &&
  tokens[k + 2]?.value === name &&
  tokens[k + 3]?.value === "(";

// A random UUID made by hand: a buffer filled by crypto/rand whose byte 6 takes
// the version mask 0x40, which lexes as the digit and an identifier. Another
// use of the mask beside random bytes is none.
function identityByHand(tokens, [start, end], random) {
  const at = (k) => tokens[k]?.value;
  const filled = new Set();
  for (let k = start; k < end; k++)
    if (calls(tokens, k, random, "Read"))
      for (let n = k + 4; n < end && at(n) !== ")"; n++)
        if (tokens[n].kind === "identifier") filled.add(at(n));
  const masked = (k) => {
    for (let n = k; n < end && tokens[n].line === tokens[k].line; n++)
      if (at(n) === "0" && /^[xX]_?40$/u.test(at(n + 1))) return true;
    return false;
  };
  for (let k = start; k < end; k++)
    if (
      filled.has(at(k)) &&
      at(k + 1) === "[" &&
      at(k + 2) === "6" &&
      at(k + 3) === "]" &&
      masked(k)
    )
      return true;
  return false;
}

// Whether the composite literal around a token is of a named type, whose keys
// are its fields. A key of a map, or of a literal without a type, is a value.
function fieldLabel(tokens, k) {
  let depth = 0;
  let open = k - 1;
  for (; open >= 0; open--) {
    const { value } = tokens[open];
    if (["}", ")", "]"].includes(value)) depth++;
    else if (["{", "(", "["].includes(value) && depth-- === 0) break;
  }
  if (tokens[open]?.value !== "{" || tokens[open - 1]?.kind !== "identifier")
    return false;
  let type = open - 1;
  while (tokens[type - 1]?.value === ".") type -= 2;
  // The element type of a map, a slice or an array ends in "]" before it.
  return !["]", "*"].includes(tokens[type - 1]?.value);
}

// The digests of a body that are only ever spelled: every use of the variable is
// hex.EncodeToString(<name>[:]). A field of another value and its label in a
// composite literal are no use of it. Two variables of one name are judged apart.
function digestsByHand(tokens, [start, end], sum, hex) {
  const at = (k) => tokens[k]?.value;
  const declared = (k) => at(k + 1) === ":" && at(k + 2) === "=";
  const assigned = (k) => {
    const equals = declared(k) ? k + 2 : k + 1;
    return at(equals) === "=" && calls(tokens, equals + 1, sum, "Sum256");
  };
  const spelled = (k) =>
    calls(tokens, k - 4, hex, "EncodeToString") &&
    at(k + 1) === "[" &&
    at(k + 2) === ":" &&
    at(k + 3) === "]" &&
    at(k + 4) === ")";
  const label = (k) =>
    ["{", ","].includes(at(k - 1)) &&
    at(k + 1) === ":" &&
    !declared(k) &&
    fieldLabel(tokens, k);
  // The variables in scope, innermost last: each block opens a scope, and a use
  // belongs to the last declaration of its name. What is declared elsewhere, as
  // a parameter or by var, stands for the whole body.
  const variables = [];
  const scopes = [new Map()];
  const found = (name) => {
    for (const scope of scopes.toReversed())
      if (scope.has(name)) return scope.get(name);
    return add(scopes[0], name);
  };
  const add = (scope, name) => {
    const variable = { name, digest: false, raw: false, spellings: 0 };
    variables.push(variable);
    scope.set(name, variable);
    return variable;
  };
  for (let k = start; k < end; k++) {
    if (at(k) === "{") scopes.push(new Map());
    else if (at(k) === "}" && scopes.length > 1) scopes.pop();
    if (tokens[k].kind !== "identifier" || at(k - 1) === "." || label(k))
      continue;
    const scope = scopes.at(-1);
    const variable =
      declared(k) && !scope.has(at(k)) ? add(scope, at(k)) : found(at(k));
    if (assigned(k)) variable.digest = true;
    else if (spelled(k)) variable.spellings++;
    else if (!declared(k)) variable.raw = true;
  }
  return variables
    .filter(({ digest, raw, spellings }) => digest && !raw && spellings > 0)
    .map(({ name }) => name);
}

function handCopyReports(row, file, tokens, functions, dependencies) {
  const alias = (specifier) =>
    dependencies.find((each) => each.specifier === specifier)?.alias;
  const random = alias("crypto/rand");
  const sum = alias("crypto/sha256");
  const hex = alias("encoding/hex");
  const { declared, literals } = functionBodies(tokens, functions);
  // A literal inside a declaration is read with it.
  const bodies = [
    ...declared,
    ...literals.filter(({ name }) => name === "package scope"),
  ].filter(({ body }) => body);
  const directory = path.posix.dirname(file);
  for (const { body, name } of bodies) {
    if (
      random &&
      directory !== identityOwner &&
      identityByHand(tokens, body, random)
    )
      row(
        `Copy of a kernel rule: ${name} makes a UUID by hand, use id.Random of ${identityOwner}`,
      );
    if (sum && hex && directory !== digestOwner)
      for (const value of digestsByHand(tokens, body, sum, hex))
        row(
          `Copy of a kernel rule: ${name} spells the digest ${value} by hand, use digest.Of of ${digestOwner}`,
        );
  }
}

// Lex Go comments and literals before inspecting imports. This scans every build
// variant without executing package initializers or downloading a Go toolchain.
// Go compilation remains responsible for syntax/types and platform selection.
// Each token records its starting line for Go's semicolon-insertion rule.
function lex(source) {
  const tokens = [];
  const comments = [];
  let i = 0;
  let line = 1;
  const move = (end) => {
    for (let k = i; k < end; k++) if (source.charCodeAt(k) === 10) line++;
    i = end;
  };
  while (i < source.length) {
    const start = i;
    const char = source[i];
    if (/\s/u.test(char)) {
      move(i + 1);
      continue;
    }
    if (source.startsWith("//", i) || source.startsWith("/*", i)) {
      const single = source.startsWith("//", i);
      const end = single
        ? source.indexOf("\n", i + 2)
        : source.indexOf("*/", i + 2);
      if (end === -1 && !single) throw new Error("Unterminated Go comment");
      const stop = end === -1 ? source.length : end + (single ? 0 : 2);
      comments.push(source.slice(start, stop));
      move(stop);
    } else if (['"', "`", "'"].includes(char)) {
      let j = i + 1;
      while (j < source.length && source[j] !== char) {
        if (char !== "`" && source[j] === "\\") j++;
        j++;
      }
      if (j >= source.length) throw new Error("Unterminated Go literal");
      j++;
      tokens.push({
        kind: char === "'" ? "rune" : "string",
        value: source.slice(start, j),
        line,
      });
      move(j);
    } else if (/[\p{L}_]/u.test(char)) {
      i++;
      while (i < source.length && /[\p{L}\p{N}_]/u.test(source[i])) i++;
      tokens.push({ kind: "identifier", value: source.slice(start, i), line });
    } else {
      tokens.push({ kind: "punctuation", value: char, line });
      i++;
    }
  }
  return { tokens, comments };
}

// Lexical statement structure for ADR-0002 shape rules. This is not a Go
// parser: it implements the spec's semicolon insertion over the token stream
// (digits lex as one-character punctuation) and assumes gofmt-able source.
const goKeywords = new Set(
  `break case chan const continue default defer else fallthrough for func go
  goto if import interface map package range return select struct switch type
  var`
    .trim()
    .split(/\s+/u),
);
const openers = new Set(["(", "[", "{"]);
const closers = new Set([")", "]", "}"]);

function endsStatement(tokens, k) {
  const token = tokens[k];
  if (!token) return false;
  if (token.kind === "string" || token.kind === "rune") return true;
  if (token.kind === "identifier")
    return (
      !goKeywords.has(token.value) ||
      ["break", "continue", "fallthrough", "return"].includes(token.value)
    );
  if (closers.has(token.value) || /^[0-9]$/u.test(token.value)) return true;
  return (
    ["+", "-"].includes(token.value) && tokens[k - 1]?.value === token.value
  );
}

// A statement boundary lies between tokens k-1 and k.
function boundary(tokens, k) {
  return (
    k === 0 ||
    (tokens[k - 1].kind === "punctuation" && tokens[k - 1].value === ";") ||
    (tokens[k].line > tokens[k - 1].line && endsStatement(tokens, k - 1))
  );
}

function closing(tokens, k) {
  let depth = 0;
  for (let j = k; j < tokens.length; j++) {
    if (tokens[j].kind !== "punctuation") continue;
    if (openers.has(tokens[j].value)) depth++;
    else if (closers.has(tokens[j].value) && !--depth) return j;
  }
  return tokens.length;
}

// After a parameter list: skip the result type; return the body brace index
// (-1 when the signature ends without a body) and the next token index.
function signature(tokens, k) {
  for (let j = k; j < tokens.length; j++) {
    const token = tokens[j];
    if (boundary(tokens, j)) return { body: -1, next: j };
    if (token.kind !== "punctuation") continue;
    if (token.value === "{") {
      if (["struct", "interface"].includes(tokens[j - 1]?.value)) {
        j = closing(tokens, j);
        continue;
      }
      return { body: j, next: closing(tokens, j) + 1 };
    }
    if (token.value === "(" || token.value === "[") j = closing(tokens, j);
    else if ([")", "]", "}", ",", "="].includes(token.value))
      return { body: -1, next: j };
  }
  return { body: -1, next: tokens.length };
}

// Top-level function and method declarations, plus whether any function
// literal with a body appears outside them. A function type followed by a
// composite literal on the same line reads as a literal (conservative).
function declarations(tokens) {
  const functions = [];
  let literal = false;
  let depth = 0;
  for (let i = 0; i < tokens.length; i++) {
    const token = tokens[i];
    if (token.kind === "punctuation") {
      if (openers.has(token.value)) depth++;
      else if (closers.has(token.value)) depth--;
      continue;
    }
    if (token.kind !== "identifier" || token.value !== "func") continue;
    if (!depth && boundary(tokens, i)) {
      let j = i + 1;
      let receiver = null;
      if (tokens[j]?.value === "(") {
        const end = closing(tokens, j);
        receiver = [j + 1, end];
        j = end + 1;
      }
      const name = tokens[j]?.kind === "identifier" ? tokens[j].value : "";
      j++;
      if (tokens[j]?.value === "[") j = closing(tokens, j) + 1;
      if (tokens[j]?.value !== "(") continue;
      const close = closing(tokens, j);
      const sig = signature(tokens, close + 1);
      functions.push({
        at: i,
        name,
        receiver,
        params: [j + 1, close],
        results: [close + 1, sig.body === -1 ? sig.next : sig.body],
        body: sig.body === -1 ? null : [sig.body + 1, sig.next - 1],
      });
      i = sig.next - 1;
      continue;
    }
    if (tokens[i + 1]?.value !== "(") continue;
    if (signature(tokens, closing(tokens, i + 1) + 1).body !== -1)
      literal = true;
  }
  return { functions, literal };
}

// ADR-0002 declaration-only predicate: a function counts as behavior unless
// it has no body, or it is a constructor (New, New<Upper>...) or a String,
// Error, GoString or Unwrap method whose body is exactly one return statement
// with no function literal.
function trivial(tokens, fn) {
  if (!fn.body) return true;
  const named = fn.receiver
    ? ["String", "Error", "GoString", "Unwrap"].includes(fn.name)
    : /^New(?:\p{Lu}|$)/u.test(fn.name);
  const [start, end] = fn.body;
  if (!named || tokens[start]?.value !== "return") return false;
  let depth = 0;
  for (let k = start; k < end; k++) {
    const token = tokens[k];
    if (k > start && !depth && boundary(tokens, k)) return false;
    if (token.kind === "identifier" && token.value === "func") return false;
    if (token.kind !== "punctuation") continue;
    if (openers.has(token.value)) depth++;
    else if (closers.has(token.value)) depth--;
  }
  return true;
}

function hasBehavior(tokens, parsed) {
  return parsed.literal || parsed.functions.some((fn) => !trivial(tokens, fn));
}

// Top-level type specs, including every spec of a grouped type: each name and
// its token index.
function typeSpecs(tokens) {
  const names = [];
  let depth = 0;
  for (let i = 0; i < tokens.length; i++) {
    const token = tokens[i];
    if (token.kind === "punctuation") {
      if (openers.has(token.value)) depth++;
      else if (closers.has(token.value)) depth--;
      continue;
    }
    if (depth || token.kind !== "identifier" || token.value !== "type")
      continue;
    if (tokens[i + 1]?.value !== "(") {
      if (tokens[i + 1]?.kind === "identifier")
        names.push({ name: tokens[i + 1].value, at: i + 1 });
      continue;
    }
    const end = closing(tokens, i + 1);
    let inner = 0;
    for (let j = i + 2; j < end; j++) {
      const part = tokens[j];
      if (part.kind === "punctuation") {
        if (openers.has(part.value)) inner++;
        else if (closers.has(part.value)) inner--;
        continue;
      }
      if (
        !inner &&
        part.kind === "identifier" &&
        (j === i + 2 || boundary(tokens, j))
      )
        names.push({ name: part.value, at: j });
    }
    i = end;
  }
  return names;
}

// Where the type of a spec begins, past the type parameters of its name. The
// bracket of an array or slice type is not a list of parameters.
function afterTypeParameters(tokens, at) {
  if (
    tokens[at]?.value !== "[" ||
    tokens[at + 1]?.kind !== "identifier" ||
    tokens[at + 2]?.value === "]"
  )
    return at;
  return closing(tokens, at) + 1;
}

// The exported type of this package that the constructor New answers first,
// behind the name of the result and its pointer, or none.
function madeByNew(tokens) {
  const fn = declarations(tokens).functions.find(
    ({ name, receiver }) => name === "New" && !receiver,
  );
  const first = fn && answered(tokens, ...fn.results, true)[0];
  if (!first) return undefined;
  let [at] = first;
  if (tokens[at]?.value === "*") at++;
  const name = tokens[at];
  if (name?.kind !== "identifier" || !/^\p{Lu}/u.test(name.value))
    return undefined;
  return tokens[at + 1]?.value === "." ? undefined : name.value;
}

// The whole if header must be `err != nil`, optionally after one init
// statement that assigns a single call to a list ending in err
// (`v, err := pkg.Open(a, b)`): the callee is a plain selector chain and its
// arguments hold no nested call, function literal, && or ||.
function errorCheck(header) {
  const values = header.map(({ value }) => value);
  let split = -1;
  for (let k = 0, depth = 0; k < header.length; k++) {
    if (header[k].kind !== "punctuation") continue;
    if (openers.has(values[k])) depth++;
    else if (closers.has(values[k])) depth--;
    else if (values[k] === ";" && !depth) {
      if (split !== -1) return false;
      split = k;
    }
  }
  if (values.slice(split + 1).join(" ") !== "err ! = nil") return false;
  if (split === -1) return true;
  const init = header.slice(0, split);
  const name = (token) =>
    token?.kind === "identifier" && !goKeywords.has(token.value);
  let k = 0;
  while (name(init[k]) && init[k + 1]?.value === ",") k += 2;
  if (
    init[k]?.value !== "err" ||
    init[k + 1]?.value !== ":" ||
    init[k + 2]?.value !== "="
  )
    return false;
  k += 3;
  if (!name(init[k])) return false;
  while (init[k + 1]?.value === "." && name(init[k + 2])) k += 2;
  if (init[k + 1]?.value !== "(" || closing(init, k + 1) !== init.length - 1)
    return false;
  const args = init.slice(k + 2, -1).map(({ value }) => value);
  return (
    !args.includes("(") &&
    !args.includes("func") &&
    !/& &|\| \|/u.test(args.join(" "))
  );
}

// Where the type of the spec named at `at` begins. A bracket opens type
// parameters only when a name follows it and then a constraint or another
// name; anything else is the length of an array or a slice.
function specType(tokens, at) {
  const next = at + 1;
  return tokens[next]?.value === "[" &&
    tokens[next + 1]?.kind === "identifier" &&
    (tokens[next + 2]?.kind === "identifier" ||
      [",", "~", "["].includes(tokens[next + 2]?.value))
    ? closing(tokens, next) + 1
    : next;
}

// The type specs that are not an unexported struct.
function openTypes(tokens) {
  return typeSpecs(tokens).filter(
    ({ name, at }) =>
      tokens[specType(tokens, at)]?.value !== "struct" ||
      !/^\p{Ll}/u.test(name),
  );
}

// ADR-0005: only an area keeps components. An area is a struct named <x>Area;
// no other struct declares an area or anything of pkg/assembly, and of the
// container's methods only start names an area.
function areaReports(tokens, functions, dependencies, count) {
  const keeper = dependencies.find(
    ({ specifier }) => specifier === `${modulePath}/pkg/assembly`,
  )?.alias;
  const area = ({ kind, value }) =>
    kind === "identifier" && /Areas?$/u.test(value);
  const kept = ({ value }, at, range) =>
    value === keeper && range[at + 1]?.value === ".";
  for (const { name, at } of typeSpecs(tokens)) {
    const start = specType(tokens, at);
    if (name.endsWith("Area") || tokens[start]?.value !== "struct") continue;
    const fields = tokens.slice(start + 1, closing(tokens, start + 1));
    if (fields.some(area) || fields.some(kept))
      count("structs that keep components outside an area");
  }
  for (const fn of functions)
    if (
      fn.receiver &&
      fn.body &&
      fn.name !== "start" &&
      receiverType(tokens, fn.receiver) === "container" &&
      tokens.slice(...fn.body).some(area)
    )
      count("container methods beside start that name an area");
}

// Boot composes; it decides nothing. Report each kind of logic per file.
function bootReports(file, source, tokens, functions, dependencies, report) {
  const counts = new Map();
  const count = (key) => counts.set(key, (counts.get(key) ?? 0) + 1);
  for (let i = 0; i < tokens.length; i++) {
    const token = tokens[i];
    if (token.kind !== "identifier") continue;
    if (["switch", "for", "select", "go"].includes(token.value))
      count(`${token.value} statements`);
    if (token.value !== "if") continue;
    let j = i + 1;
    for (let depth = 0; j < tokens.length; j++) {
      const value = tokens[j].kind === "punctuation" ? tokens[j].value : "";
      if (value === "(" || value === "[") depth++;
      else if (value === ")" || value === "]") depth--;
      else if (value === "{" && !depth) break;
    }
    if (!errorCheck(tokens.slice(i + 1, j)))
      count("conditions other than err != nil");
  }
  // ADR-0005: a container file declares its areas, any number of unexported
  // structs, and no other type, so no container type can be named outside.
  if (inEngine(file).startsWith("boot/container/")) {
    const open = openTypes(tokens).filter(
      ({ name, at }) =>
        !serveOwners.get(inEngine(file))?.includes(name) ||
        tokens[at + 1]?.value !== "struct",
    ).length;
    if (open) counts.set("container types other than unexported structs", open);
    areaReports(tokens, functions, dependencies, count);
  } else {
    const types = typeSpecs(tokens).length;
    if (types > 1)
      counts.set("top-level types beyond one namespace type", types - 1);
  }
  const lines = source.split("\n").length - (source.endsWith("\n") ? 1 : 0);
  if (lines > bootLineBudget)
    counts.set(
      `lines beyond the ${bootLineBudget}-line budget`,
      lines - bootLineBudget,
    );
  // One finding per kind and file; its amount is the occurrence count or the
  // excess, so any growth in an already reported file is visible.
  for (const [kind, total] of [...counts].sort())
    report("GO_BOOT_LOGIC", file, kind, total);
}

// The brace that opens the literal x.Deps{ or x.Deps[...]{ whose package name
// stands at k, and -1 where none does.
function depsLiteral(tokens, k) {
  if (
    tokens[k]?.kind !== "identifier" ||
    tokens[k + 1]?.value !== "." ||
    tokens[k + 2]?.value !== "Deps"
  )
    return -1;
  const at = tokens[k + 3]?.value === "[" ? closing(tokens, k + 3) + 1 : k + 3;
  return tokens[at]?.value === "{" ? at : -1;
}

// The parenthesis that closes a call of complete or assembly.Complete at k, and
// -1 where no such call starts there.
function completed(tokens, k) {
  const plain = tokens[k]?.value === "complete" && tokens[k - 1]?.value !== ".";
  const qualified =
    tokens[k]?.value === "assembly" &&
    tokens[k + 1]?.value === "." &&
    tokens[k + 2]?.value === "Complete";
  if (!plain && !qualified) return -1;
  const at = plain ? k + 1 : k + 3;
  return tokens[at]?.value === "(" ? closing(tokens, at) : -1;
}

// A constructor x.New... of boot gets the Deps of its owner, as a literal or as
// a variable made from one, through complete.
function partsReports(file, tokens, functions, add) {
  const made = functions
    .filter(({ body }) => body)
    .map(({ at, body: [start, end] }) => {
      const names = new Set();
      for (let k = start; k < end; k++) {
        if (tokens[k].kind !== "identifier") continue;
        let value = k + 1;
        if (tokens[value]?.value === ":") value++;
        if (tokens[value]?.value !== "=") continue;
        value++;
        if (tokens[value]?.value === "&") value++;
        if (depsLiteral(tokens, value) !== -1) names.add(tokens[k].value);
      }
      return { at, end, names };
    });
  for (let i = 2; i < tokens.length; i++) {
    const { kind, value } = tokens[i];
    if (
      kind !== "identifier" ||
      !/^New(?![\p{Ll}])/u.test(value) ||
      tokens[i - 1].value !== "." ||
      tokens[i - 2].kind !== "identifier"
    )
      continue;
    let open = i + 1;
    if (tokens[open]?.value === "[") open = closing(tokens, open) + 1;
    if (tokens[open]?.value !== "(") continue;
    const end = closing(tokens, open);
    const names = made.find((fn) => fn.at < i && i < fn.end)?.names;
    for (let k = open + 1; k < end; k++) {
      const checked = completed(tokens, k);
      if (checked !== -1) {
        k = checked;
        continue;
      }
      const literal = depsLiteral(tokens, k);
      const variable =
        names?.has(tokens[k].value) &&
        tokens[k - 1].value !== "." &&
        ![".", ":"].includes(tokens[k + 1].value);
      if (literal === -1 && !variable) continue;
      add(
        "GO_UNCHECKED_PARTS",
        file,
        `${tokens[i - 2].value}.${value} gets ${variable ? tokens[k].value : `${tokens[k].value}.Deps`} without complete`,
      );
      if (literal !== -1) k = closing(tokens, literal);
    }
  }
}

function receiverType(tokens, [start, end]) {
  const ids = [];
  for (let k = start; k < end; k++) {
    if (tokens[k].value === "[") k = closing(tokens, k);
    else if (tokens[k].kind === "identifier") ids.push(tokens[k].value);
  }
  return ids.at(-1);
}

function splitList(tokens, [start, end]) {
  const groups = [[]];
  let depth = 0;
  for (let k = start; k < end; k++) {
    const value = tokens[k].value;
    if (tokens[k].kind === "punctuation") {
      if (openers.has(value)) depth++;
      else if (closers.has(value)) depth--;
      else if (value === "," && !depth) {
        groups.push([]);
        continue;
      }
    }
    groups.at(-1).push(value);
  }
  return groups.filter((group) => group.length);
}

// The bytes of a pinned compiler input change only with a native qualification,
// so a rule that asks for new bytes reads the list and leaves them out.
function pinnedInputs(root) {
  const file = path.join(root, "tooling/shell-platform.json");
  if (!fs.existsSync(file)) return new Set();
  const { compilerInputs } = JSON.parse(fs.readFileSync(file, "utf8"));
  return new Set(compilerInputs.map((input) => input.path));
}

// The engine's own Go: the program, its launcher of development and the kits.
const writtenGo = (file, source) =>
  [`${engineRoot}/`, "cmd/", "pkg/"].some((root) => file.startsWith(root)) &&
  !/^\/\/ Code generated .* DO NOT EDIT\.$/mu.test(
    source.slice(0, source.search(/^package\b/mu)),
  );

// One Go number of any base, without a sign. A sign inside it belongs to its
// exponent, which a hexadecimal number writes after `p` alone.
const goNumber = new RegExp(
  `^(?:${[
    String.raw`0[xX][\da-fA-F_]*(?:\.[\da-fA-F_]*)?[pP][+-]?\d[\d_]*`,
    String.raw`0[xX][\da-fA-F_]+`,
    String.raw`0[bB][01_]+`,
    String.raw`0[oO][0-7_]+`,
    String.raw`\d[\d_]*(?:\.[\d_]*)?(?:[eE][+-]?\d[\d_]*)?`,
    String.raw`\.\d[\d_]*(?:[eE][+-]?\d[\d_]*)?`,
  ].join("|")})i?$`,
  "u",
);

// The names a signature gives its results; `(int, pkg.T, C[int])` gives none.
function resultNames(tokens, [start, end]) {
  if (tokens[start]?.value !== "(") return new Set();
  const groups = splitList(tokens, [start + 1, closing(tokens, start)]);
  const named = groups.some(
    ([first, next, inner, ...rest]) =>
      /^[\p{L}_]/u.test(first) &&
      !goKeywords.has(first) &&
      next !== undefined &&
      // `x ...T` names a variadic parameter, `pkg.T` names nothing.
      (next !== "." || inner === ".") &&
      (next !== "[" || inner === "]" || rest.at(-1) !== "]"),
  );
  return new Set(named ? groups.map(([first]) => first) : []);
}

// What one `return` of a getter may give: a literal, a package-level name or a
// field path of the receiver; a named result is a local name. It is read from
// the tokens, so a conversion, a call, an operator, an index and a composite
// literal are all something else.
function simpleValue(value, receiver, results, aliases) {
  if (value.length === 1 && ["string", "rune"].includes(value[0].kind))
    return true;
  const text = value.map((token) => token.value).join("");
  if (goNumber.test(text)) return true;
  const name = (token, at) =>
    at % 2
      ? token.value === "."
      : token.kind === "identifier" && !goKeywords.has(token.value);
  if (!(value.length % 2) || !value.every(name)) return false;
  const [first] = value;
  if (results.has(first.value)) return false;
  if (value.length === 1) return first.value !== receiver;
  return (
    first.value === receiver || (value.length === 3 && aliases.has(first.value))
  );
}

// ADR-0002: no function is written on one line. An empty body and a simple
// getter stay. Function literals are no declarations.
function oneLineReports(file, tokens, functions, dependencies, report) {
  const aliases = new Set(dependencies.map(({ alias }) => alias));
  for (const fn of functions) {
    if (!fn.body) continue;
    const [start, end] = fn.body;
    if (tokens[end].line !== tokens[fn.at].line) continue;
    const body = tokens.slice(start, end).filter(({ value }) => value !== ";");
    if (!body.length) continue;
    // `(c Code)` and `(c *Code)` name their receiver, `(Code)` does not.
    const [from, to] = fn.receiver ?? [0, 0];
    const named =
      to - from > 1 &&
      (tokens[from + 1].kind === "identifier" ||
        tokens[from + 1].value === "*");
    const getter =
      fn.params[0] === fn.params[1] &&
      body[0].value === "return" &&
      simpleValue(
        body.slice(1),
        named ? tokens[from].value : null,
        resultNames(tokens, fn.results),
        aliases,
      );
    if (getter) continue;
    const owner = fn.receiver
      ? `${receiverType(tokens, fn.receiver)}.${fn.name}`
      : fn.name;
    report(
      "GO_ONE_LINE",
      file,
      `Function ${owner} stands on one line: put its body on lines of its own (only an empty body and a getter that returns a field, a constant, a literal or a package name stay on one)`,
    );
  }
}

// Keep an initialism together, including before another word as in ReadURLState.
function operationWords(name) {
  return name.split(/(?<=\p{Ll}|\p{N})(?=\p{Lu})|(?=\p{Lu}\p{Ll})/u);
}

function namesOperation(name, stem) {
  return (
    name.toLowerCase() === stem ||
    operationWords(name).some((word) => word.toLowerCase() === stem)
  );
}

function takesContext(params) {
  return (
    params[0]?.length <= 4 && params[0].slice(-3).join("") === "context.Context"
  );
}

function operationResult(tokens, fn) {
  const results = tokens
    .slice(...fn.results)
    .map(({ value }) => value)
    .join(" ");
  return results === "error" || results === `( * ${fn.name}Result , error )`;
}

// ADR-0002 allows context alone when an operation needs no input.
function operationReports(file, zone, tokens, parsed, report, add) {
  const directory = path.posix.dirname(file);
  if (zone.service)
    for (const fn of parsed.functions) {
      const operation = operationOf(tokens, fn);
      if (!operation) continue;
      const words = operationWords(fn.name);
      if (
        words.length < 2 ||
        !/^\p{Lu}\p{Ll}+$/u.test(words[0]) ||
        fn.name.includes("_")
      )
        add(
          "GO_OPERATION_NAME",
          file,
          `${operation.name} must name a verb and its entity in camel case`,
        );
      if (!operation.method) continue;
      if (sessionPackages.has(directory)) continue;
      const params = splitList(tokens, fn.params);
      const input = params[1] ?? [];
      const valid =
        takesContext(params) &&
        (params.length === 1 ||
          (params.length === 2 &&
            input.length <= 2 &&
            [`${fn.name}Command`, `${fn.name}Query`].includes(input.at(-1)))) &&
        operationResult(tokens, fn);
      if (!valid)
        report(
          "GO_OPERATION_SHAPE",
          file,
          `Service.${fn.name} must take context.Context alone or (context.Context, ${fn.name}Command or ${fn.name}Query) and return (*${fn.name}Result, error), or error when nothing is worth returning`,
        );
      // One name for the input everywhere; a method that ignores it writes _.
      const wanted = input.at(-1)?.endsWith("Query") ? "q" : "cmd";
      if (valid && input.length === 2 && !["_", wanted].includes(input[0]))
        report(
          "GO_OPERATION_SHAPE",
          file,
          `Service.${fn.name} names its input ${input[0]}; write ${wanted}`,
        );
    }
  for (const { name, at } of typeSpecs(tokens)) {
    let open = afterTypeParameters(tokens, at + 1);
    if (tokens[open]?.value === "=") open++;
    const empty =
      tokens[open]?.value === "struct" && tokens[open + 2]?.value === "}";
    if (zone.service && /(?:Command|Query)$/u.test(name) && empty)
      report(
        "GO_OPERATION_SHAPE",
        file,
        `${name} has no field: take only context.Context`,
      );
    if (!exported(name)) continue;
    // A result that says nothing is the error alone. An alias says no more.
    if (
      (zone.layer === "app" || inPorts(file)) &&
      name.endsWith("Result") &&
      empty
    )
      report(
        "GO_OPERATION_SHAPE",
        file,
        `${name} has no field: return only the error`,
      );
    if (zone.service && /(?:Request|Response)$/u.test(name))
      report(
        "GO_OPERATION_SHAPE",
        file,
        `Application type ${name} uses a wire suffix; use Command, Query or Result`,
      );
    if (zone.layer === "peers" && /(?:Command|Query)$/u.test(name))
      report(
        "GO_OPERATION_SHAPE",
        file,
        `Contract type ${name} uses an application suffix; use Request or Response`,
      );
  }
}

function unquote(literal) {
  if (literal[0] === "`") return literal.slice(1, -1).replaceAll("\r", "");
  return literal
    .slice(1, -1)
    .replace(
      /\\(x[0-9a-fA-F]{2}|u[0-9a-fA-F]{4}|U[0-9a-fA-F]{8}|[0-7]{3}|[abfnrtv\\"'])/gu,
      (_, escape) => {
        if (escape[0] === "x" || escape[0] === "u" || escape[0] === "U")
          return String.fromCodePoint(Number.parseInt(escape.slice(1), 16));
        if (/^[0-7]/u.test(escape))
          return String.fromCodePoint(Number.parseInt(escape, 8));
        return (
          { a: "\x07", b: "\b", f: "\f", n: "\n", r: "\r", t: "\t", v: "\v" }[
            escape
          ] ?? escape
        );
      },
    );
}

function imports(tokens) {
  const result = [];
  for (let i = 0; i < tokens.length; i++) {
    if (tokens[i].kind !== "identifier" || tokens[i].value !== "import")
      continue;
    i++;
    const grouped = tokens[i]?.value === "(";
    if (grouped) i++;
    do {
      while (tokens[i]?.value === ";") i++;
      if (grouped && tokens[i]?.value === ")") break;
      let alias;
      if (tokens[i]?.kind === "identifier" || tokens[i]?.value === ".")
        alias = tokens[i++].value;
      if (tokens[i]?.kind !== "string")
        throw new Error("Malformed Go import declaration");
      const specifier = unquote(tokens[i++].value);
      if (
        !specifier ||
        /[\s\\]/u.test(specifier) ||
        specifier.split("/").some((part) => ["", ".", ".."].includes(part))
      )
        throw new Error("Invalid Go import path");
      result.push({
        specifier,
        alias: alias ?? specifier.split("/").at(-1),
        aliased: alias !== undefined,
      });
    } while (grouped && i < tokens.length);
    if (grouped && tokens[i]?.value !== ")")
      throw new Error("Unterminated Go import block");
    if (!grouped) i--;
  }
  return result;
}

const moduleWord = new RegExp(`\\b(?:${[...modules].join("|")})\\b`, "u");
// Every name read through one import: alias.Name.
function selected(tokens, alias) {
  const names = new Set();
  for (let i = 0; i < tokens.length - 2; i++)
    if (
      tokens[i].kind === "identifier" &&
      tokens[i].value === alias &&
      tokens[i - 1]?.value !== "." &&
      tokens[i + 1].value === "."
    )
      names.add(tokens[i + 2].value);
  return names;
}

// ADR-0007: whether a request of the envelope kit is made here: a value of it, a
// new one or a variable. An adapter takes the request of its caller, and passing
// that one on is no call of its own.
function makesRequest(tokens, alias) {
  const at = (i) => tokens[i]?.value;
  return tokens.some((token, i) => {
    if (
      token.kind !== "identifier" ||
      token.value !== alias ||
      at(i - 1) === "." ||
      at(i + 1) !== "." ||
      at(i + 2) !== "Request"
    )
      return false;
    if (at(i - 1) === "(" && at(i - 2) === "new") return true;
    if (at(i + 3) === "{") return !isResult(tokens, i);
    return isVariable(tokens, i);
  });
}

// Whether the type at i is the result of a function whose body follows it: only
// there does a type stand behind a closed list of parameters.
function isResult(tokens, i) {
  let before = i - 1;
  while (["*", "]"].includes(tokens[before]?.value)) {
    if (tokens[before].value === "]")
      while (before > 0 && tokens[before].value !== "[") before--;
    before--;
  }
  return tokens[before]?.value === ")";
}

// Whether the type at i is that of a declared variable, alone, beside others or in
// a group.
function isVariable(tokens, i) {
  let before = i - 1;
  if (tokens[before]?.kind !== "identifier") return false;
  while (tokens[before - 1]?.value === ",") before -= 2;
  if (tokens[before - 1]?.value === "var") return true;
  // Back to the bracket that holds it: a group of variables opens behind var.
  for (let depth = 0; before >= 0; before--) {
    const { value } = tokens[before];
    if ([")", "}", "]"].includes(value)) depth++;
    else if (["(", "{", "["].includes(value) && depth-- === 0)
      return value === "(" && tokens[before - 1]?.value === "var";
  }
  return false;
}

// The packaged app has its own composition root. Its entire import graph
// starts with these two closed sets of direct dependencies.
const launcherImports = new Set([
  `${modulePath}/${engineRoot}/modules/release/inbound/cli/launcher`,
  `${modulePath}/${engineRoot}/modules/release/infra/clients/desktop`,
  `${modulePath}/${engineRoot}/modules/release/infra/clients/sparkle`,
  `${modulePath}/${engineRoot}/modules/release/app/services/supervise`,
  `${modulePath}/pkg/assembly`,
  `${modulePath}/pkg/clock`,
  commandTable,
]);

function localRule(from, to, target, source) {
  if (from.kind === "launcher")
    return inEngine(target) === "boot/launcher"
      ? null
      : "GO_LAUNCHER_DEPENDENCY";
  // ADR-0005: only the composition root assembles.
  if (target === "pkg/assembly" && from.kind !== "boot")
    return "GO_ASSEMBLY_IMPORT";
  if (target === callKit && from.kind !== "boot" && from.layer !== "rpc")
    return "GO_RPC_IMPORT";
  if (from.kind === "module") {
    if (["boot", "cmd", "launcher"].includes(to.kind))
      return "GO_MODULE_TO_BOOT";
    if (to.kind === "kernel" && to.layer === "infra")
      return "GO_MODULE_TO_KERNEL_INFRA";
    if (to.kind === "module" && to.module !== from.module)
      return from.layer === "infra" && from.peer && to.layer === "peers"
        ? null
        : "GO_CROSS_MODULE";
    if (from.layer === "domain")
      return (to.kind === "module" && to.layer === "domain") ||
        (to.kind === "kernel" && to.layer === "domain")
        ? null
        : "GO_LAYER_DIRECTION";
    if (from.layer === "peers")
      return (to.kind === "module" &&
        ["peers", "app", "domain"].includes(to.layer)) ||
        (to.kind === "kernel" && to.layer === "domain")
        ? null
        : "GO_CONTRACT_LEAK";
    if (from.layer === "app") {
      if (from.service && to.service && target !== source)
        return "GO_SERVICE_DEPENDENCY";
      return (to.kind === "module" && ["domain", "app"].includes(to.layer)) ||
        (to.kind === "kernel" && ["domain", "app"].includes(to.layer))
        ? null
        : "GO_LAYER_DIRECTION";
    }
    // ADR-0003 command adapter: own contracts/app/domain, kernel domain/app,
    // kits, pkg/ipc, the generated wire and the command kit. Never its own infra,
    // an rpc or command package, a framed kit, boot or cmd (the module
    // and kernel-infra refusals above already cover another module, boot, cmd
    // and kernel infrastructure).
    if (from.layer === "cli")
      return (to.kind === "module" &&
        ["peers", "app", "domain"].includes(to.layer)) ||
        (to.kind === "kernel" && ["domain", "app"].includes(to.layer)) ||
        ["kit", "ipc", "generated", "cli"].includes(to.kind)
        ? null
        : "GO_COMMAND_DEPENDENCY";
    // Typed inbound adapter: one package for each service. It maps a request to
    // its own module's use case and never reaches infra, another adapter, boot
    // or the contract of another module.
    if (from.layer === "rpc")
      return (to.kind === "module" &&
        ["peers", "app", "domain"].includes(to.layer)) ||
        (to.kind === "kernel" && ["domain", "app"].includes(to.layer)) ||
        (to.kind === "contract" && to.module === from.module) ||
        ["kit", "ipc", "generated", "framed"].includes(to.kind)
        ? null
        : "GO_RPC_DEPENDENCY";
    // A job calls its own module's use case when its time has come.
    if (from.layer === "jobs")
      return (to.kind === "module" && ["app", "domain"].includes(to.layer)) ||
        (to.kind === "kernel" && ["domain", "app"].includes(to.layer)) ||
        to.kind === "kit"
        ? null
        : "GO_LAYER_DIRECTION";
    // Infrastructure may use stateless kits but never an inbound adapter.
    return ["module", "kernel", "ipc", "generated", "kit"].includes(to.kind) &&
      !(to.kind === "module" && ["cli", "jobs", "rpc"].includes(to.layer))
      ? null
      : "GO_LAYER_DIRECTION";
  }
  if (from.kind === "kit")
    return (to.kind === "kernel" && ["domain", "app"].includes(to.layer)) ||
      ["kit", "ipc"].includes(to.kind)
      ? null
      : "GO_KIT_DEPENDENCY";
  if (from.kind === "kernel") {
    if (to.kind === "module") return "GO_KERNEL_TO_MODULE";
    if (from.layer === "domain")
      return to.kind === "kernel" && to.layer === "domain"
        ? null
        : "GO_LAYER_DIRECTION";
    if (from.layer === "app")
      return to.kind === "kernel" && ["domain", "app"].includes(to.layer)
        ? null
        : "GO_LAYER_DIRECTION";
    return to.kind === "kernel" ? null : "GO_LAYER_DIRECTION";
  }
  if (from.kind === "generated")
    return to.kind === "generated" ? null : "GO_GENERATED_DEPENDENCY";
  if (from.kind === "contract")
    return to.kind === "contract" && [from.module, "method"].includes(to.module)
      ? null
      : "GO_GENERATED_DEPENDENCY";
  if (from.kind === "cmd") {
    // The containers are boot's own; a command line enters through boot.
    if (inEngine(target) === "boot/container") return "GO_CONTAINER_IMPORT";
    if (to.launcher) return "GO_CMD_NOT_THIN";
    return to.kind === "boot" ? null : "GO_CMD_NOT_THIN";
  }
  if (from.kind === "devtool") return "GO_DEV_TOOL_DEPENDENCY";
  if (from.kind === "framed")
    return ["ipc", "generated", "kit", "framed"].includes(to.kind) ||
      (from.calls && to.kind === "contract" && to.module === "method") ||
      (to.kind === "kernel" && ["domain", "app"].includes(to.layer))
      ? null
      : "GO_KIT_DEPENDENCY";
  if (from.kind === "cli")
    return to.kind === "kit" || (to.kind === "kernel" && to.layer === "domain")
      ? null
      : "GO_KIT_DEPENDENCY";
  if (from.kind === "ipc")
    return ["ipc", "generated"].includes(to.kind) ? null : "GO_IPC_DEPENDENCY";
  return null;
}

// ADR-0002 file structure: x.go pairs with at most x_test.go (platform
// suffixes included), <package>_test.go is the only unpaired test, files with
// behavior outside boot, cmd and gen have their test, and boot holds its files
// and its containers with no test data and no tests but those of a container:
// beside its file, or container_test.go for what several of them share.
function structureReports(
  files,
  bootTestdata,
  behavior,
  clauses,
  tests,
  report,
  add,
) {
  const directories = new Map();
  for (const file of files) {
    const name = goFileName(path.posix.basename(file));
    if (!name) continue;
    const directory = path.posix.dirname(file);
    if (!directories.has(directory))
      directories.set(directory, { sources: new Map(), tests: [] });
    const entry = directories.get(directory);
    const key = name.platform ? `${name.stem}_${name.platform}` : name.stem;
    if (name.test) entry.tests.push({ file, key, name });
    else entry.sources.set(key, file);
  }
  const listed = (stems) =>
    [...stems]
      .sort()
      .map((stem) => `${stem}.go`)
      .join(", ");
  for (const [directory, entry] of directories) {
    const zone = classify(directory);
    if (zone.kind === "boot") {
      for (const { file } of entry.tests)
        report(
          "GO_BOOT_TEST",
          file,
          "Boot only configures and assembles, so it has no tests: a rule belongs to its module, whole-graph tests live under tests/",
        );
      const [stems, owner] = {
        boot: [bootFiles, "Boot"],
        "boot/container": [containerFiles, "A container"],
        "boot/launcher": [new Set(["launcher"]), "The launcher"],
      }[inEngine(directory)] ?? [null, ""];
      for (const [key, file] of entry.sources)
        if (!stems)
          report(
            "GO_BOOT_FILE",
            file,
            `Boot holds only the subpackages ${engineRoot}/boot/container and ${engineRoot}/boot/launcher`,
          );
        else if (!stems.has(key))
          report("GO_BOOT_FILE", file, `${owner} holds only ${listed(stems)}`);
      continue;
    }
    const packageNames = new Set([
      path.posix.basename(directory),
      ...(clauses.get(directory) ?? []),
    ]);
    for (const { file, key, name } of entry.tests)
      if (
        !entry.sources.has(key) &&
        !(name.platform === "" && packageNames.has(name.stem))
      )
        report("GO_TEST_ORPHAN", file, `No ${key}.go beside this test`);
    if (["cmd", "gen"].includes(scopeOf(directory))) continue;
    for (const { file, key } of entry.tests)
      if (entry.sources.has(key) && !packageNames.has(key) && !tests.has(file))
        add(
          "GO_TEST_HOLLOW",
          file,
          "Paired test file declares no test, fuzz target, benchmark or example",
        );
    const tested = new Set(entry.tests.map(({ key }) => key));
    for (const [key, file] of entry.sources)
      if (behavior.get(file) && !tested.has(key))
        report("GO_TEST_MISSING", file, `Behavior without ${key}_test.go`);
  }
  for (const directory of bootTestdata)
    report("GO_BOOT_TEST", directory, "Boot has no test data");
}

// ADR-0002: an operation owns its input and result, including grouped types.
// Services have no required constructor file.
function operationTypes(files, operations, refuse) {
  for (const { name, tokens } of files)
    for (const spec of typeSpecs(tokens)) {
      const match = /^(.+)(?:Command|Query|Result)$/u.exec(spec.name);
      if (!match) continue;
      const owner = operations.get(match[1]);
      if (owner && owner !== name)
        refuse(
          name,
          `${spec.name} belongs with Service.${match[1]} in ${path.posix.basename(owner)}`,
        );
    }
}

// A file list is also the list of operations of a client or peer.
const clientSource = (file) =>
  /^modules\/[^/]+\/infra\/(clients|peers)\/[^/]+\/[^/]+$/u.test(
    inEngine(file),
  );

// Record is a verb when it names the operation in the file.
function recordsOperation(file, tokens) {
  if (classify(path.posix.dirname(file)).service)
    return declarations(tokens).functions.some(
      (fn) => namesOperation(fn.name, "record") && operationOf(tokens, fn),
    );
  return (
    clientSource(file) &&
    declarations(tokens).functions.some(
      (fn) =>
        fn.receiver &&
        fn.name === "Record" &&
        exported(receiverType(tokens, fn.receiver)),
    )
  );
}

// Names used by error, fmt, encoding/json and io. Read and Write are also
// workspace operations, so their byte slice parameter matters.
// A method counts as one of these only with the types that the protocol gives it.
const clientProtocols = new Map(
  Object.entries({
    Error: ["->string"],
    Unwrap: ["->error", "->[]error"],
    Is: ["error->bool"],
    As: ["any->bool"],
    String: ["->string"],
    MarshalJSON: ["->[]byte,error"],
    UnmarshalJSON: ["[]byte->error"],
    Read: ["[]byte->int,error"],
    Write: ["[]byte->int,error"],
    ReadAt: ["[]byte,int64->int,error"],
    WriteAt: ["[]byte,int64->int,error"],
    ReadFrom: ["io.Reader->int64,error"],
    WriteTo: ["io.Writer->int64,error"],
    Seek: ["int64,int->int64,error"],
    ReadByte: ["->byte,error"],
    UnreadByte: ["->error"],
    WriteByte: ["byte->error"],
    ReadRune: ["->rune,int,error"],
    UnreadRune: ["->error"],
    WriteString: ["string->int,error"],
  }),
);

function protocolMethod(tokens, fn) {
  if (fn.name === "Close") return true;
  const inputs = signatureTypes(tokens, listed(tokens, ...fn.params, true));
  const results = signatureTypes(tokens, answered(tokens, ...fn.results, true));
  const shape = `${inputs}->${results}`;
  return clientProtocols.get(fn.name)?.includes(shape) ?? false;
}

function clientFileReports(file, source, tokens, functions, report) {
  if (!clientSource(file) || fallback(file, source)) return;
  const methods = functions.filter((fn) => {
    if (!fn.receiver || !exported(fn.name) || protocolMethod(tokens, fn))
      return false;
    return exported(receiverType(tokens, fn.receiver));
  });
  if (!methods.length) return;
  const stem = goFileName(path.posix.basename(file))?.stem;
  if (methods.length === 1) {
    const method = methods[0];
    if (method.name.toLowerCase() === stem) return;
    // The one operation that gives the client its purpose can stand with New.
    const owner = receiverType(tokens, method.receiver);
    if (
      typeSpecs(tokens).some(({ name }) => name === owner) &&
      functions.some(
        (fn) =>
          !fn.receiver &&
          /^New(?:[A-Z]|$)/u.test(fn.name) &&
          answered(tokens, ...fn.results, true).some(([start, end]) => {
            const at = tokens[start].value === "*" ? start + 1 : start;
            return end === at + 1 && tokens[at].value === owner;
          }),
      )
    )
      return;
  }
  report(
    "GO_CLIENT_FILE",
    file,
    `One file named after each operation: ${methods.map((fn) => fn.name).join(", ")}`,
  );
}

// ADR-0004: a capability and a typed server are found by one path. The package
// app/capabilities/<name> declares Capability and New in capability.go, the
// package inbound/rpc/<service> declares Server, New and Server.Register in server.go.
// Every other public method of the type has a file of its own beside it.
function roleReports(sources, report) {
  const packages = new Map();
  for (const source of sources) {
    const directory = path.posix.dirname(source.name);
    const [, , outer, ...own] = inEngine(directory).split("/");
    const [layer, first, ...rest] = outer === "inbound" ? own : [outer, ...own];
    let role;
    if (classify(directory).service) role = { type: "Service" };
    else if (layer === "app" && first === "capabilities" && rest.length === 1)
      role = { file: "capability.go", type: "Capability", own: [] };
    else if (layer === "rpc" && first && !rest.length)
      role = { file: "server.go", type: "Server", own: ["Register"] };
    else continue;
    if (!packages.has(directory)) packages.set(directory, { role, files: [] });
    packages.get(directory).files.push(source);
  }
  for (const [directory, { role, files }] of packages) {
    const refuse = (file, detail) => report("GO_ROLE_FILE", file, detail);
    const operations = new Map();
    let found = false;
    for (const { name, tokens } of files) {
      const { functions } = declarations(tokens);
      const methods = (
        role.type === "Service"
          ? functions.filter((fn) => operationOf(tokens, fn)?.method)
          : functions.filter(
              (fn) =>
                fn.receiver &&
                exported(fn.name) &&
                receiverType(tokens, fn.receiver) === role.type,
            )
      ).map((fn) => fn.name);
      if (role.type === "Service")
        for (const method of methods) operations.set(method, name);
      if (!role.file || path.posix.basename(name) !== role.file) {
        if (methods.length > 1)
          refuse(name, `One file for each method: ${methods.join(", ")}`);
        continue;
      }
      found = true;
      if (!typeSpecs(tokens).some((spec) => spec.name === role.type))
        refuse(name, `${role.file} declares no type ${role.type}`);
      const constructs = functions.some(
        (fn) =>
          !fn.receiver &&
          fn.name === "New" &&
          returnsPointer(tokens, fn, role.type),
      );
      if (!constructs)
        refuse(name, `${role.file} declares no New that returns *${role.type}`);
      for (const own of role.own)
        if (!methods.includes(own))
          refuse(name, `${role.file} declares no ${role.type}.${own}`);
      const others = methods.filter((method) => !role.own.includes(method));
      if (others.length)
        refuse(name, `Belongs in its own file: ${others.join(", ")}`);
    }
    if (role.type === "Service") operationTypes(files, operations, refuse);
    else if (!found) refuse(directory, `Missing ${role.file}`);
  }
}

// ADR-0002 decision 4: a use case is an exported method of Service, or an
// exported function or method that takes a Command or a Query.
function operationOf(tokens, fn) {
  if (!exported(fn.name)) return null;
  // Every parameter that takes a Command or a Query, as its type is written.
  const takes = listed(tokens, ...fn.params, true).flatMap(([from, to]) => {
    const written = tokens.slice(from, to).map(({ value }) => value);
    const names = written.filter(
      (value, at) =>
        /(?:Command|Query)$/u.test(value) &&
        tokens[from + at - 1]?.value !== ".",
    );
    return names.length ? [{ shape: written.join(" "), names }] : [];
  });
  const inputs = takes.flatMap(({ names }) => names);
  const method = fn.receiver && receiverType(tokens, fn.receiver) === "Service";
  const params = splitList(tokens, fn.params);
  // A context-only method on a service handle returns the operation's own
  // result or error. Port implementations can return other packages' types.
  const noInput =
    fn.receiver &&
    params.length === 1 &&
    takesContext(params) &&
    operationResult(tokens, fn);
  if (!method && !inputs.length && !noInput) return null;
  const name = fn.receiver
    ? `${receiverType(tokens, fn.receiver)}.${fn.name}`
    : fn.name;
  const shapes = takes.map(({ shape }) => shape);
  return { fn, name, inputs, shapes, method };
}

// The types that a signature names as the input and the result of an operation.
const operationNames = (tokens, { fn, inputs }) => [
  ...inputs,
  ...tokens
    .slice(...fn.results)
    .map(({ value }) => value)
    .filter((value) => value.endsWith("Result")),
];

// Every top-level declaration of a file, in source order.
function topLevel(tokens, functions) {
  return [
    ...typeSpecs(tokens).map(({ name, at }) => ({ kind: "type", name, at })),
    ...["const", "var"].flatMap((kind) =>
      specs(tokens, kind).map(([at]) => ({
        kind,
        name: tokens[at].value,
        at,
      })),
    ),
    ...functions.map((fn) => ({
      kind: "func",
      name: fn.receiver
        ? `${receiverType(tokens, fn.receiver)}.${fn.name}`
        : fn.name,
      at: fn.at,
      fn,
    })),
  ].sort((a, b) => a.at - b.at);
}

// One operation name with one input is one use case, on whatever receivers it
// stands: the inner call and its door.
const oneUseCase = ([first, ...others]) =>
  others.every(
    ({ fn, shapes }) =>
      fn.receiver &&
      first.fn.receiver &&
      fn.name === first.fn.name &&
      shapes.length === 1 &&
      first.shapes.length === 1 &&
      shapes[0] === first.shapes[0],
  );

// A use case file reads: Command or Query, Result, the operation, the rest.
function orderReports(file, tokens, declared, operations, report) {
  const row = numbered("GO_USECASE_ORDER", file, report);
  const [operation] = operations;
  const { fn, inputs } = operation;
  const commands = new Set([`${fn.name}Command`, `${fn.name}Query`, ...inputs]);
  const results = new Set([
    `${fn.name}Result`,
    ...operations
      .filter((other) => other.fn.name === fn.name)
      .flatMap((other) => operationNames(tokens, other))
      .filter((name) => name.endsWith("Result")),
  ]);
  // Of one use case on several receivers, only the operations themselves stand
  // between the first and the last.
  const own = new Set(operations.map((other) => other.fn.at));
  const last = oneUseCase(operations) ? operations.at(-1).fn.at : fn.at;
  let result;
  for (const item of declared) {
    const input = item.kind === "type" && commands.has(item.name);
    const answer = item.kind === "type" && results.has(item.name);
    const label = `${item.kind} ${item.name}`;
    if (item.at > fn.at) {
      if (input || answer) row(`${label} stands after ${operation.name}`);
      else if (item.at < last && !own.has(item.at))
        row(`${label} stands between the operations of ${fn.name}`);
      continue;
    }
    if (item.at === fn.at) continue;
    if (answer) result ??= label;
    else if (!input) row(`${label} stands before ${operation.name}`);
    else if (result) row(`${result} stands before ${label}`);
  }
}

// A use case file holds one use case, whatever its receiver, and an operation
// of another receiver keeps its input and result. Two methods of Service and
// their types are GO_ROLE_FILE, which blocks everywhere.
function useCaseFileReports(files, report) {
  const methods = new Set();
  const users = new Map();
  for (const { name, tokens } of files) {
    const operations = declarations(tokens).functions.flatMap(
      (fn) => operationOf(tokens, fn) ?? [],
    );
    for (const operation of operations) {
      if (operation.method) methods.add(operation.fn.name);
      for (const type of operationNames(tokens, operation)) {
        if (!users.has(type))
          users.set(type, { label: operation.name, files: new Set() });
        users.get(type).files.add(name);
      }
    }
    if (
      operations.length > 1 &&
      !operations.every(({ method }) => method) &&
      !oneUseCase(operations)
    )
      report(
        "GO_USECASE_ORDER",
        name,
        `One use case for each file: ${operations.map((operation) => operation.name).join(", ")}`,
      );
  }
  for (const { name, tokens } of files)
    for (const spec of typeSpecs(tokens)) {
      const owner = users.get(spec.name);
      if (
        owner &&
        !owner.files.has(name) &&
        !methods.has(spec.name.replace(/(?:Command|Query|Result)$/u, ""))
      )
        report(
          "GO_USECASE_ORDER",
          name,
          `${spec.name} belongs with ${owner.label} in ${path.posix.basename([...owner.files][0])}`,
        );
    }
}

// A service file names an operation or a private step. The door of ADR-0004
// for live objects also counts when For and the named method share a file.
function namedReports(file, tokens, functions, operations, report) {
  const stem = goFileName(path.posix.basename(file))?.stem;
  if (operations.some(({ fn }) => namesOperation(fn.name, stem))) return;
  // A private step of Service can have its own file under its exact name.
  if (
    !operations.length &&
    functions.some(
      (fn) =>
        fn.receiver &&
        receiverType(tokens, fn.receiver) === "Service" &&
        fn.name === stem &&
        takesContext(splitList(tokens, fn.params)),
    )
  )
    return;
  const types = new Set(typeSpecs(tokens).map(({ name }) => name));
  const door =
    functions.some((fn) => !fn.receiver && fn.name === "For") &&
    functions.some(
      (fn) =>
        fn.receiver &&
        exported(fn.name) &&
        fn.name.toLowerCase() === stem &&
        types.has(receiverType(tokens, fn.receiver)),
    );
  if (door) return;
  report(
    "GO_SERVICE_EXTRA",
    file,
    operations.length
      ? `Use case ${operations[0].name} stands in ${path.posix.basename(file)}`
      : "No use case",
  );
}

// service.go holds Service and New. Each operation has its own file.
function serviceFileReports(directory, files, report) {
  useCaseFileReports(
    files.filter(({ name }) => name !== `${directory}/service.go`),
    report,
  );
  const home = `${directory}/service.go`;
  let service;
  for (const { name, tokens } of files) {
    const { functions } = declarations(tokens);
    const operations = functions.flatMap((fn) => operationOf(tokens, fn) ?? []);
    if (name === home) {
      service = { tokens, functions };
      for (const operation of operations)
        report("GO_SERVICE_EXTRA", home, `Use case ${operation.name}`);
      continue;
    }
    namedReports(name, tokens, functions, operations, report);
    if (operations.length)
      orderReports(
        name,
        tokens,
        topLevel(tokens, functions),
        operations,
        report,
      );
  }
  const refuse = (file, detail) => report("GO_SERVICE_FILE", file, detail);
  if (!service) return refuse(directory, "Missing service.go");
  const { tokens, functions } = service;
  if (!typeSpecs(tokens).some((spec) => spec.name === "Service"))
    refuse(home, "service.go declares no type Service");
  if (
    !functions.some(
      (fn) =>
        !fn.receiver &&
        fn.name === "New" &&
        returnsPointer(tokens, fn, "Service"),
    )
  )
    refuse(home, "service.go declares no New that returns *Service");
}

// Whether a function answers the pointer to the type itself, alone or with an
// error: not a slice, a map or a function that holds it.
function returnsPointer(tokens, fn, type) {
  const [first, ...rest] = answered(tokens, ...fn.results, true);
  return (
    first !== undefined &&
    tokens[first[0]].value === "*" &&
    tokens[first[0] + 1]?.value === type &&
    rest.length <= 1 &&
    rest.every(([from]) => tokens[from].value === "error")
  );
}

// Methods that the standard library calls through its own interfaces.
const standardMethods = new Set(
  `As Close Deadline Done Err Error Format GoString Is Len Less MarshalJSON
  MarshalText Read ServeHTTP String Swap Unwrap UnmarshalJSON UnmarshalText
  Value Write`.split(/\s+/u),
);

// What production Go says of the names of other packages: the qualified names of
// each import, the selectors of each package and the methods of any interface.
function usage(files) {
  const names = new Map();
  const whole = new Set();
  const selectors = new Map();
  const methods = new Set(standardMethods);
  const importers = new Map();
  const into = (map, key, value) => {
    if (!map.has(key)) map.set(key, new Set());
    map.get(key).add(value);
  };
  for (const { name, tokens, dependencies } of files) {
    const directory = path.posix.dirname(name);
    const imported = new Map();
    const aliases = new Set();
    for (const { alias, specifier } of dependencies) {
      aliases.add(alias);
      if (!specifier.startsWith(`${modulePath}/`)) continue;
      const target = specifier.slice(modulePath.length + 1);
      into(importers, target, directory);
      if (alias === ".") whole.add(target);
      else imported.set(alias, target);
    }
    for (let i = 0; i < tokens.length; i++) {
      const { value } = tokens[i];
      if (value === "interface" && tokens[i + 1]?.value === "{") {
        for (const [start] of statements(tokens, i + 2, closing(tokens, i + 1)))
          if (tokens[start + 1]?.value === "(")
            methods.add(tokens[start].value);
        continue;
      }
      if (value !== "." || tokens[i + 1]?.kind !== "identifier") continue;
      const left = tokens[i - 1]?.value;
      if (tokens[i - 2]?.value !== "." && aliases.has(left)) {
        const target = imported.get(left);
        if (target) into(names, target, tokens[i + 1].value);
      } else into(selectors, tokens[i + 1].value, directory);
    }
  }
  return { names, whole, selectors, methods, importers };
}

// The token ranges of a type that a user of it can see: of a struct only its
// exported and embedded fields.
function seen(tokens, from, end) {
  if (tokens[from]?.value !== "struct" || tokens[from + 1]?.value !== "{")
    return [[from, end]];
  return statements(tokens, from + 2, closing(tokens, from + 1)).filter(
    ([start, stop]) => {
      const next = tokens[start + 1];
      return (
        exported(tokens[start].value) ||
        tokens[start].value === "*" ||
        stop - start === 1 ||
        next?.value === "."
      );
    },
  );
}

// An exported name of a service or a capability has a user in another production
// package, or a used signature, a Command, Query or Result, or an interface
// needs it. A method is judged by its name alone, so a namesake elsewhere hides
// an unused one and nothing used is reported. What the standard itself demands,
// `home.type` and its constructor New in `home.file`, is not judged.
function exportReports(directory, home, files, used, report) {
  if (used.whole.has(directory)) return;
  const declared = new Map();
  const types = new Set();
  const methods = [];
  const demanded = new Set();
  for (const { name: file, tokens } of files) {
    const { functions } = declarations(tokens);
    if (file === `${directory}/${home.file}`) {
      if (typeSpecs(tokens).some(({ name }) => name === home.type))
        demanded.add(home.type);
      if (
        functions.some(
          (fn) =>
            !fn.receiver &&
            fn.name === "New" &&
            returnsPointer(tokens, fn, home.type),
        )
      )
        demanded.add("New");
    }
    for (const { name, at } of typeSpecs(tokens)) {
      const [, end] = statements(tokens, at, tokens.length)[0];
      types.add(name);
      declared.set(name, {
        tokens,
        ranges: seen(tokens, specType(tokens, at), end),
      });
    }
    for (const keyword of ["const", "var"])
      for (const [start, end] of specs(tokens, keyword)) {
        let k = start;
        do declared.set(tokens[k].value, { tokens, ranges: [[start, end]] });
        while (tokens[k + 1]?.value === "," && (k += 2) < end);
      }
    for (const fn of functions)
      if (fn.receiver) methods.push({ tokens, fn });
      else declared.set(fn.name, { tokens, ranges: [fn.params, fn.results] });
  }
  const needed = new Set();
  const queue = [];
  const need = (name) => {
    if (!declared.has(name) || needed.has(name)) return;
    needed.add(name);
    queue.push(declared.get(name));
  };
  const external = used.names.get(directory) ?? new Set();
  for (const name of declared.keys())
    if (
      external.has(name) ||
      (types.has(name) && /(?:Command|Query|Result)$/u.test(name))
    )
      need(name);
  const unused = [];
  for (const { tokens, fn } of methods) {
    if (!exported(fn.name)) continue;
    const users = used.selectors.get(fn.name);
    if (
      used.methods.has(fn.name) ||
      (users && (users.size > 1 || !users.has(directory)))
    )
      queue.push({ tokens, ranges: [fn.params, fn.results] });
    else unused.push(`${receiverType(tokens, fn.receiver)}.${fn.name}`);
  }
  for (const { tokens, ranges } of queue)
    for (const [start, end] of ranges)
      for (let k = start; k < end; k++)
        if (tokens[k - 1]?.value !== ".") need(tokens[k].value);
  for (const name of declared.keys())
    if (exported(name) && !needed.has(name) && !demanded.has(name))
      unused.push(name);
  for (const name of unused)
    report(
      "GO_INTERNAL_EXPORT",
      directory,
      `No other production package uses ${name}`,
    );
}

// ADR-0002: a method of a repository port names a verb and what the store keeps.
// A value that a port method takes or hands out, a transaction or an open file,
// is named by its type already, so its methods may keep one word. So may Close.
function storeNameReports(files, report) {
  const types = new Map();
  for (const file of files) {
    const [module, rest] = file.name.split("/app/ports/");
    if (!rest) continue;
    const { tokens } = file;
    const home = path.posix.dirname(file.name);
    const near = new Map();
    for (const { alias, specifier } of file.dependencies)
      if (specifier.startsWith(`${modulePath}/${module}/app/ports/`))
        near.set(alias, specifier.slice(modulePath.length + 1));
    for (const [start, end] of specs(tokens, "type")) {
      const name = tokens[start].value;
      let from = afterTypeParameters(tokens, start + 1);
      if (tokens[from]?.value === "=") from++;
      types.set(`${home}.${name}`, {
        file: file.name,
        name,
        tokens,
        home,
        near,
        from,
        end,
        store: rest.startsWith("repo/"),
      });
    }
  }
  const methodsOf = ({ tokens, from, end }) =>
    tokens[from]?.value !== "interface"
      ? []
      : statements(tokens, from + 2, end - 1)
          .filter(([at]) => tokens[at + 1]?.value === "(")
          .map(([at, to]) => {
            const last = closing(tokens, at + 1);
            return {
              name: tokens[at].value,
              takes: [at + 2, last],
              gives: [last + 1, to],
            };
          });
  // The port types that a method of some port takes or gives: values that pass
  // between a store and its caller, not stores.
  const passed = new Set();
  const follow = ({ tokens, home, near }, [start, end]) => {
    for (let k = start; k < end; k++) {
      const { value, kind } = tokens[k];
      if (value === "func" && tokens[k + 1]?.value === "(") {
        const last = closing(tokens, k + 1);
        for (const each of listed(tokens, k + 2, last))
          follow({ tokens, home, near }, each);
        const to =
          tokens[last + 1]?.value === "(" ? closing(tokens, last + 1) + 1 : end;
        for (const each of answered(tokens, last + 1, to))
          follow({ tokens, home, near }, each);
        k = to - 1;
      } else if (value === "struct" && tokens[k + 1]?.value === "{") {
        const last = closing(tokens, k + 1);
        for (const [at, to] of statements(tokens, k + 2, last)) {
          // `A, B T` holds its type behind its names, an embedded type is all.
          let held = at;
          while (tokens[held + 1]?.value === ",") held += 2;
          const next = tokens[held + 1];
          const embedded =
            held + 1 >= to ||
            tokens[at].value === "*" ||
            next.value === "." ||
            next.kind === "string";
          follow({ tokens, home, near }, [embedded ? at : held + 1, to]);
        }
        k = last;
      } else if (value === "interface" && tokens[k + 1]?.value === "{")
        k = closing(tokens, k + 1);
      else if (kind === "identifier") {
        const other = tokens[k + 1]?.value === ".";
        const folder = other ? near.get(value) : home;
        if (other) k += 2;
        const key = `${folder}.${tokens[k].value}`;
        const named = types.get(key);
        if (!named || passed.has(key)) continue;
        passed.add(key);
        follow(named, [named.from, named.end]);
      }
    }
  };
  for (const port of types.values())
    for (const { takes, gives } of methodsOf(port))
      for (const each of [
        ...listed(port.tokens, ...takes),
        ...answered(port.tokens, ...gives),
      ])
        follow(port, each);
  for (const [key, port] of types)
    if (port.store && !passed.has(key))
      for (const { name } of methodsOf(port))
        if (name !== "Close" && operationWords(name).length < 2)
          report(
            "GO_PORT_METHOD",
            port.file,
            `${port.name}.${name} must name a verb and what the store keeps`,
          );
}

// The services and capabilities of the modules. A capability is consumed through
// a port that boot fills, so its consumers cannot be counted from syntax, and a
// large service is only worth a look: both are notes that never block.
const serviceFileBudget = 20;
function serviceReports(files, report, note) {
  const packages = new Map();
  for (const file of files) {
    const directory = path.posix.dirname(file.name);
    const zone = classify(directory);
    if (!zone.service && !zone.capability) continue;
    if (!packages.has(directory)) packages.set(directory, { zone, files: [] });
    packages.get(directory).files.push(file);
  }
  const used = usage(files);
  for (const [directory, { zone, files: own }] of packages) {
    const home = zone.service
      ? { file: "service.go", type: "Service" }
      : { file: "capability.go", type: "Capability" };
    exportReports(directory, home, own, used, report);
    if (zone.service) {
      serviceFileReports(directory, own, report);
      if (own.length > serviceFileBudget)
        note(
          "GO_SERVICE_SIZE",
          directory,
          `${own.length} production files, more than ${serviceFileBudget}`,
        );
      continue;
    }
    const users = [...(used.importers.get(directory) ?? [])].filter(
      (user) => classify(user).kind !== "boot",
    );
    if (users.length < 2)
      note(
        "GO_CAPABILITY_USERS",
        directory,
        `${users.length} importing packages outside boot: count its consumers in boot`,
      );
  }
}

// Whether a folder may hold files of a module's infra: a folder of one adapter,
// what only helps a client or a repository in internal/<word> below it, or any
// folder below it for what no Go file is.
const infraFolder = (held, below) => {
  const [top, , layer, kind, ...rest] = held.split("/");
  return (
    top !== "modules" ||
    layer !== "infra" ||
    (infraKinds.has(kind) &&
      (below
        ? rest.length > 0
        : rest.length === 1 ||
          (kind !== "peers" && rest.length === 3 && rest[1] === "internal")))
  );
};
const infraShape =
  "infra holds only clients/<name>, peers/<name> and repos/<name>, and internal/<word> below a client or a repository";

// ADR-0002: an imported package of a module is called by its own name and the
// role of the folder it lies in, always and not only in a collision. A package
// of the domain has no role and keeps its plain name.
const importRoles = new Map([
  ["app/services", "svc"],
  ["app/capabilities", "cap"],
  ["app/ports", "port"],
  ["inbound/rpc", "rpc"],
  ["inbound/cli", "cli"],
  ["inbound/jobs", "job"],
  ["inbound/peers", "peer"],
  ["infra/repos", "repo"],
  ["infra/clients", "client"],
  ["infra/peers", "peer"],
]);
const importedModules = `${modulePath}/${engineRoot}/modules/`;

// The name of each package of a module that one file imports. Where two would
// share a name, each that has a role says its module. Of two domain packages the
// one a module is named after keeps its name, and a package in no layer yields
// to one from outside the modules.
function importNames(imported, outside) {
  const names = new Map();
  const shared = new Map();
  for (const each of imported) {
    const own = path.posix.basename(each.inside);
    const folder = path.posix.dirname(each.inside);
    const role = importRoles.get(folder) ?? "";
    const name = own.endsWith(role) ? own : own + role;
    names.set(each, name);
    shared.set(name, [
      ...(shared.get(name) ?? []),
      { each, heart: folder === "domain" && !role },
    ]);
  }
  for (const [name, same] of shared) {
    const hearts = same.filter(({ heart }) => heart).length;
    for (const { each, heart } of same) {
      const alone = same.length === 1 && !(outside.has(name) && !heart);
      if (alone || (heart && (hearts === 1 || each.module === name))) continue;
      names.set(each, each.module + name);
    }
  }
  return names;
}

// The variables of a file that carry the name of a package it imports:
// receivers, parameters, named results, `:=` and `var`.
function hiddenReports(file, tokens, imported, report) {
  const row = numbered("GO_IMPORT_HIDDEN", file, report);
  const hides = (kind, name) => {
    if (imported.has(name))
      row(`${kind} ${name} hides the imported package ${imported.get(name)}`);
  };
  const signatureNames = (params, results) => {
    for (const [kind, range] of [
      ["parameter", params],
      ["result", results],
    ])
      if (range)
        for (const name of resultNames(tokens, range)) hides(kind, name);
  };
  // Where the signature of a declaration ends: a `func` before it is a type.
  const headers = new Map();
  for (const fn of declarations(tokens).functions) {
    if (!fn.body) continue;
    headers.set(fn.at, fn.body[0] - 1);
    if (fn.receiver) {
      const [from, to] = fn.receiver;
      const next = tokens[from + 1];
      if (
        to - from > 1 &&
        (next.kind === "identifier" || ["*", "("].includes(next.value))
      )
        hides("receiver", tokens[from].value);
    }
    signatureNames([fn.params[0] - 1, fn.params[1] + 1], fn.results);
  }
  for (let i = 0; i < tokens.length; i++) {
    const { value, kind } = tokens[i];
    if (value === ":" && tokens[i + 1]?.value === "=") {
      let k = i - 1;
      while (tokens[k]?.kind === "identifier") {
        hides("variable", tokens[k].value);
        if (tokens[k - 1]?.value !== ",") break;
        k -= 2;
      }
    }
    if (kind !== "identifier") continue;
    if (headers.has(i)) {
      i = headers.get(i);
      continue;
    }
    if (value === "func" && tokens[i + 1]?.value === "(") {
      const close = closing(tokens, i + 1);
      const sig = signature(tokens, close + 1);
      // A function type binds no name.
      if (sig.body !== -1) {
        signatureNames([i + 1, close + 1], [close + 1, sig.body]);
        // What the signature holds are types too.
        i = sig.body;
      }
    }
    if (value !== "var") continue;
    const block = tokens[i + 1]?.value === "(";
    const end = block ? closing(tokens, i + 1) : tokens.length;
    const starts = block
      ? statements(tokens, i + 2, end).map(([start]) => start)
      : [i + 1];
    for (let k of starts) {
      hides("variable", tokens[k].value);
      while (tokens[k + 1]?.value === ",")
        hides("variable", tokens[(k += 2)].value);
    }
  }
}

// Both rules of import names, over every Go file of the repository, tests too.
function importReports(root, childWorktrees, report) {
  const files = [];
  const walk = (relative) => {
    for (const entry of fs
      .readdirSync(path.join(root, relative), { withFileTypes: true })
      .sort((a, b) => a.name.localeCompare(b.name))) {
      const name = relative ? `${relative}/${entry.name}` : entry.name;
      if (entry.isDirectory()) {
        if (
          ![".git", "node_modules", "_output", "dist"].includes(name) &&
          entry.name !== "testdata" &&
          !childWorktrees.has(name)
        )
          walk(name);
      } else if (entry.isFile() && name.endsWith(".go")) files.push(name);
    }
  };
  walk("");
  const read = (file) => {
    try {
      const { tokens } = lex(fs.readFileSync(path.join(root, file), "utf8"));
      return { tokens, dependencies: imports(tokens) };
    } catch {
      // Production Go that does not lex is GO_PARSE; a test is the compiler's.
      return null;
    }
  };
  const clauses = new Map();
  // The package clause of a folder of this repository, or the folder's name.
  const clauseOf = (directory) => {
    if (clauses.has(directory)) return clauses.get(directory);
    let clause = path.posix.basename(directory);
    const first = files.find(
      (file) =>
        path.posix.dirname(file) === directory && !file.endsWith("_test.go"),
    );
    const tokens = first && read(first)?.tokens;
    const at = tokens?.findIndex(({ value }) => value === "package") ?? -1;
    if (at >= 0) clause = tokens[at + 1]?.value ?? clause;
    clauses.set(directory, clause);
    return clause;
  };
  const localClause = (specifier) =>
    specifier.startsWith(`${modulePath}/`)
      ? clauseOf(specifier.slice(modulePath.length + 1))
      : null;
  for (const file of files) {
    const parsed = read(file);
    if (!parsed) continue;
    const imported = [];
    const outside = new Set();
    const known = new Map();
    // A package may be imported more than once: every name it is given is
    // judged, and a blank import gives none.
    for (const { specifier, alias, aliased } of parsed.dependencies) {
      if (aliased && alias === "_") continue;
      const own =
        specifier.startsWith(importedModules) &&
        specifier.slice(importedModules.length).split("/");
      let found = aliased ? alias : localClause(specifier);
      if (own && own.length > 1) {
        const [module, ...rest] = own;
        const inside = rest.join("/");
        const clause = localClause(specifier);
        imported.push({
          module,
          inside,
          specifier,
          found,
          clause,
          aliased,
        });
      } else {
        found ??= /^v\d+$/u.test(alias) ? specifier.split("/").at(-2) : alias;
        outside.add(found);
      }
      if (found !== ".") known.set(found, specifier);
    }
    const first = new Map();
    for (const each of imported)
      if (!first.has(each.specifier)) first.set(each.specifier, each);
    const names = importNames([...first.values()], outside);
    const uses = new Map();
    for (const name of names.values())
      uses.set(name, (uses.get(name) ?? 0) + 1);
    for (const each of imported) {
      const name = names.get(first.get(each.specifier));
      if (uses.get(name) > 1)
        report(
          "GO_IMPORT_NAME",
          file,
          `imports ${each.specifier} as ${each.found}; another import has the name ${name} too: split the file`,
        );
      else if (each.found !== name)
        report(
          "GO_IMPORT_NAME",
          file,
          `imports ${each.specifier} as ${each.found}; its name is ${name}`,
        );
      else if (each.aliased && name === each.clause)
        report(
          "GO_IMPORT_NAME",
          file,
          `imports ${each.specifier} with the alias ${each.found}; its name is ${name} without an alias`,
        );
    }
    hiddenReports(file, parsed.tokens, known, report);
  }
}

// The engine has one root. Its folders stand nowhere else, whatever file they
// hold, it holds nothing but them, and no package of it is a transport.
const engineFolders = ["boot", "cmd", "kernel", "modules"];
const engineNames =
  /^(?:boot|cmd\/(?:farol|launcher)|kernel|modules|pkg\/kernel)\//u;
function placeReport(file, add) {
  const own = inEngine(file).split("/");
  const folders = file.split("/").slice(0, -1);
  if (own[0] !== "..") {
    if (
      !engineFolders.includes(own[0]) ||
      own.slice(0, -1).includes("transport")
    )
      add(
        "GO_ENGINE_ROOT",
        file,
        `The engine holds only ${engineFolders.join(", ")}, and no transport`,
      );
  } else if (
    engineNames.test(file) ||
    (file.endsWith(".go") && folders.includes("modules"))
  )
    add("GO_ENGINE_ROOT", file, `The engine lives only under ${engineRoot}`);
}

// A registered, ignored child checkout is another source owner, not this Go
// module. Never infer that boundary from a directory name or a .git file alone.
function registeredChildWorktrees(root) {
  if (!fs.existsSync(path.join(root, ".git"))) return new Set();
  const git = (...args) => {
    const result = spawnSync("git", ["-C", root, ...args], {
      encoding: "utf8",
      timeout: 5000,
      maxBuffer: 2 * 1024 * 1024,
    });
    if (result.error || result.status !== 0)
      throw Error("Git source boundary unavailable");
    return result.stdout;
  };
  const physicalRoot = fs.realpathSync(root);
  if (
    fs.realpathSync(git("rev-parse", "--show-toplevel").trim()) !== physicalRoot
  )
    throw Error("Git source root mismatch");
  const children = new Set();
  for (const field of git("worktree", "list", "--porcelain", "-z").split(
    "\0",
  )) {
    if (!field.startsWith("worktree ")) continue;
    const candidate = field.slice(9);
    const relative = path.relative(physicalRoot, candidate);
    if (!relative || relative.startsWith("..") || path.isAbsolute(relative))
      continue;
    if (!fs.existsSync(candidate) || fs.realpathSync(candidate) !== candidate)
      continue;
    const ignored = spawnSync(
      "git",
      ["-C", root, "check-ignore", "--quiet", "--", relative],
      {
        timeout: 5000,
      },
    );
    if (ignored.error || ![0, 1].includes(ignored.status))
      throw Error("Git ignore boundary unavailable");
    if (ignored.status === 0 && git("ls-files", "-z", "--", relative) === "")
      children.add(relative.split(path.sep).join("/"));
  }
  return children;
}

export function checkGoArchitecture(root, options = {}) {
  root = path.resolve(root);
  const violations = [];
  const reports = [];
  const report = (code, file, detail, amount) =>
    reports.push({
      code,
      file,
      detail,
      ...(amount === undefined ? {} : { amount }),
    });
  const files = [];
  const bootTestdata = [];
  const add = (code, file, detail) => violations.push({ code, file, detail });
  // Go packages under tests are test-only fixtures/harnesses, even when their
  // filenames do not end in _test.go. They are not production architecture.
  // Root dist preserves historical generated output; nested source dist stays scanned.
  const skip = new Set([".git", "node_modules", "_output", "dist", "tests"]);
  const held = [];
  let childWorktrees = new Set();
  try {
    childWorktrees = registeredChildWorktrees(root);
  } catch {
    add(
      "GO_WORKTREE_BOUNDARY_UNAVAILABLE",
      ".git",
      "Cannot establish registered source ownership",
    );
  }
  function walk(directory, relative = "") {
    for (const entry of fs
      .readdirSync(directory, { withFileTypes: true })
      .sort((a, b) => a.name.localeCompare(b.name))) {
      const name = relative ? `${relative}/${entry.name}` : entry.name;
      if (
        skip.has(name) ||
        [
          "tests/architecture/go-fixtures",
          "tests/architecture/fixtures",
        ].includes(name)
      )
        continue;
      const absolute = path.join(directory, entry.name);
      if (entry.isSymbolicLink()) {
        add("GO_SYMLINK", name, "Source tree symlinks are not scanned");
        continue;
      }
      // Finder writes it into a folder that somebody looks at; Git ignores it.
      if (entry.isFile() && entry.name === ".DS_Store") continue;
      if (entry.isDirectory() && childWorktrees.has(name)) continue;
      if (
        entry.isDirectory() &&
        entry.name === "testdata" &&
        inEngine(name).startsWith("boot/")
      )
        bootTestdata.push(name);
      if (!entry.isDirectory() && name.startsWith("transport/"))
        held.push(name);
      if (entry.isFile()) placeReport(name, add);
      if (
        entry.isFile() &&
        !name.endsWith(".go") &&
        !infraFolder(inEngine(relative), true)
      )
        report("GO_INFRA_SHAPE", relative, infraShape);
      if (entry.isDirectory()) walk(absolute, name);
      else if (entry.name === "go.mod" && relative)
        add("GO_NESTED_MODULE", name, "The product is one Go module");
      else if (entry.name.endsWith(".go")) files.push(name);
    }
  }
  walk(root);
  for (const file of held)
    report(
      "GO_TRANSPORT_ROOT",
      file,
      "Inbound adapters live in modules, shared mechanics in kits",
    );
  const production = files.filter((file) => !file.endsWith("_test.go"));
  const mod = path.join(root, "go.mod");
  if (fs.existsSync(mod)) {
    const source = fs.readFileSync(mod, "utf8").replace(/\/\/[^\n]*/gu, "");
    if (/^module[ \t]+"?([^"\s]+)"?[ \t]*$/mu.exec(source)?.[1] !== modulePath)
      add("GO_MODULE_IDENTITY", "go.mod", `Expected ${modulePath}`);
    if (!/^go[ \t]+1\.27\.3[ \t]*$/mu.test(source))
      add("GO_TOOLCHAIN", "go.mod", "Expected Go 1.27.3");
  } else if (production.length)
    add(
      "GO_MODULE_MISSING",
      "go.mod",
      "Root production Go requires the declared module",
    );
  const packages = new Set(production.map((file) => path.posix.dirname(file)));
  const graph = new Map(
    [...packages].map((directory) => [directory, new Set()]),
  );
  const edges = [];
  const behavior = new Map();
  const tests = new Set();
  const clauses = new Map();
  const sources = [];
  const parsedFiles = [];
  const pinned = pinnedInputs(root);
  for (const file of files) {
    const directory = path.posix.dirname(file);
    const zone = classify(directory);
    const source = fs.readFileSync(path.join(root, file), "utf8");
    // Only the generator-owned surfaces may use protoc's .pb.go convention, and
    // a contract its .connect.go.
    const generated =
      ["generated", "contract"].includes(zone.kind) &&
      /^\/\/ Code generated .* DO NOT EDIT\.$/mu.test(source);
    const name = goFileName(path.posix.basename(file));
    if (
      !(
        generated &&
        (zone.kind === "contract"
          ? /^[a-z][a-z0-9]*\.(?:pb|connect)\.go$/u
          : /^[a-z][a-z0-9]*\.pb\.go$/u
        ).test(path.posix.basename(file))
      ) &&
      !name
    )
      add(
        "GO_SHORT_NAME",
        file,
        "Use one lowercase stem with only the _test suffix and Go toolchain _GOOS/_GOARCH suffixes",
      );
    const { tokens } = lex(source);
    if (
      ["utils", "helpers", "manager", "info", "record"].includes(name?.stem) &&
      !(
        name.stem === "record" &&
        (name.test
          ? clientSource(file) ||
            (zone.service &&
              production.includes(file.replace(/_test\.go$/u, ".go")))
          : recordsOperation(file, tokens))
      )
    )
      add("GO_GENERIC_NAME", file, "Name the concrete responsibility");
    if (
      typeSpecs(tokens).some(
        ({ name, at }) =>
          name.endsWith("Dependencies") &&
          tokens[afterTypeParameters(tokens, at + 1)]?.value === "struct",
      )
    )
      add("GO_GENERIC_NAME", file, "What a constructor needs is named Deps");
    const layer = layerTypes.find(([folder]) => folder.test(directory));
    if (
      layer &&
      name?.stem !== layer[1].toLowerCase() &&
      !fallback(file, source) &&
      typeSpecs(tokens).some((spec) => spec.name === layer[1])
    )
      add(
        "GO_ROLE_FILE",
        file,
        `${layer[1]} stands in ${layer[1].toLowerCase()}.go`,
      );
    const made = layer && madeByNew(tokens);
    if (made && made !== layer[1])
      add(
        "GO_GENERIC_NAME",
        file,
        `The type ${made} of its New is named ${layer[1]}`,
      );
    if (inside(directory, kernelRoot) && !zone.layout)
      add(
        "GO_KERNEL_LAYOUT",
        file,
        `Kernel admits only ${kernelRoot}/domain/<word> and ${kernelRoot}/app/pkg/<topic>`,
      );
    if (!infraFolder(inEngine(path.posix.dirname(file)), false))
      report("GO_INFRA_SHAPE", path.posix.dirname(file), infraShape);
    // Tests may use filesystem doubles; they never grant production exceptions.
    if (file.endsWith("_test.go")) {
      if (
        declarations(tokens).functions.some(
          (fn) =>
            !fn.receiver &&
            /^(?:Test|Fuzz|Benchmark|Example)(?!\p{Ll})/u.test(fn.name) &&
            // TestMain(m *testing.M) sets the package up.
            !(
              fn.name === "TestMain" &&
              tokens
                .slice(...fn.params)
                .some(
                  ({ value }, at, all) =>
                    value === "M" && all[at - 1]?.value === ".",
                )
            ),
        )
      )
        tests.add(file);
      if (inPorts(file))
        report("GO_PORT_SHAPE", file, "Test file in a port package");
      continue;
    }
    if (zone.kind === "unclassified")
      add(
        "GO_UNCLASSIFIED",
        file,
        "Production Go has no approved architecture owner",
      );
    let parsed;
    let dependencies;
    try {
      parsed = lex(source);
      dependencies = imports(parsed.tokens);
    } catch (error) {
      add("GO_PARSE", file, error.message);
      continue;
    }
    parsedFiles.push({ name: file, tokens: parsed.tokens, dependencies });
    domainErrorReports(
      (detail) => add("GO_DOMAIN_ERROR", file, detail),
      file,
      parsed.tokens,
      dependencies,
    );
    entityReports(file, parsed.tokens, (detail) =>
      add("GO_DOMAIN_ENTITY", file, detail),
    );
    portReports(file, parsed.tokens, report);
    edges.push({
      directory,
      targets: buildTargets.filter((target) => builtFor(name, source, target)),
      locals: dependencies
        .filter(({ specifier }) => specifier.startsWith(`${modulePath}/`))
        .map(({ specifier }) => specifier.slice(modulePath.length + 1)),
    });
    const clause = parsed.tokens.findIndex(
      (token) => token.kind === "identifier" && token.value === "package",
    );
    if (clause >= 0 && parsed.tokens[clause + 1])
      clauses.set(
        directory,
        new Set([
          ...(clauses.get(directory) ?? []),
          parsed.tokens[clause + 1].value,
        ]),
      );
    const copy = numbered("GO_KERNEL_COPY", file, report);
    if (zone.kind !== "kernel") kernelCopyReports(copy, parsed.tokens);
    if (!["generated", "contract"].includes(zone.kind)) {
      nameReports(file, zone, parsed.tokens, report);
      aliasReports(file, parsed.tokens, dependencies, report);
      const shape = declarations(parsed.tokens);
      behavior.set(file, hasBehavior(parsed.tokens, shape));
      if (!pinned.has(file) && writtenGo(file, source)) {
        oneLineReports(
          file,
          parsed.tokens,
          shape.functions,
          dependencies,
          report,
        );
        handCopyReports(
          copy,
          file,
          parsed.tokens,
          shape.functions,
          dependencies,
        );
      }
      operationReports(file, zone, parsed.tokens, shape, report, add);
      if (zone.kind === "module") {
        clientFileReports(file, source, parsed.tokens, shape.functions, report);
        sources.push({ name: file, tokens: parsed.tokens, dependencies });
        moduleReports(
          file,
          parsed.tokens,
          shape.functions,
          dependencies,
          report,
        );
      }
      if (zone.kind === "boot") {
        bootReports(
          file,
          source,
          parsed.tokens,
          shape.functions,
          dependencies,
          report,
        );
        partsReports(file, parsed.tokens, shape.functions, add);
      }
    }
    if (
      parsed.comments.some((comment) =>
        /^\/\/go:linkname(?:\s|$)/u.test(comment),
      )
    )
      add("GO_LINKNAME", file, "Linkname bypasses the import graph");
    if (pure(zone)) {
      for (let i = 0; i < parsed.tokens.length; i++) {
        const token = parsed.tokens[i];
        if (
          token.kind === "identifier" &&
          ["print", "println"].includes(token.value) &&
          parsed.tokens[i + 1]?.value === "(" &&
          parsed.tokens[i - 1]?.value !== "."
        )
          add(
            "GO_PURE_AMBIENT",
            file,
            `Builtin ${token.value} writes to ambient output`,
          );
        if (
          token.kind === "identifier" &&
          token.value === "Local" &&
          parsed.tokens[i - 1]?.value === "." &&
          parsed.tokens[i + 1]?.value === "("
        )
          add("GO_PURE_AMBIENT", file, "Local reads the ambient timezone");
      }
    }
    for (const { specifier, alias } of dependencies) {
      if (zone.launcher && !launcherImports.has(specifier))
        add("GO_LAUNCHER_DEPENDENCY", file, specifier);
      if (specifier === "plugin")
        add(
          "GO_DYNAMIC_LOADER",
          file,
          "Plugin loading bypasses static dependencies",
        );
      if (
        rpcLibraries.some((library) => inside(specifier, library)) &&
        !libraryAdmitted(zone, specifier)
      )
        add("GO_RPC_IMPORT", file, specifier);
      if (pure(zone)) {
        if (specifier === "unsafe" || specifier === "C")
          add("GO_PURE_ESCAPE", file, `Forbidden escape import ${specifier}`);
        if (alias === ".")
          add(
            "GO_PURE_DOT_IMPORT",
            file,
            "Dot imports obscure ambient selectors",
          );
        const selectors = pureSelectors.get(specifier);
        if (selectors)
          for (let i = 0; i < parsed.tokens.length - 2; i++) {
            if (
              parsed.tokens[i].kind === "identifier" &&
              parsed.tokens[i].value === alias &&
              parsed.tokens[i + 1].value === "." &&
              !selectors.has(parsed.tokens[i + 2].value) &&
              // Generated schema validators may parse wire timestamps. Domain
              // and application code must supply an explicit location instead.
              !(
                zone.kind === "generated" &&
                specifier === "time" &&
                parsed.tokens[i + 2].value === "Parse"
              )
            )
              add(
                "GO_PURE_AMBIENT",
                file,
                `Unapproved pure selector ${specifier}.${parsed.tokens[i + 2].value}`,
              );
          }
      }
      if (specifier.startsWith(`${modulePath}/`)) {
        const target = specifier.slice(modulePath.length + 1);
        if (!packages.has(target))
          add("GO_LOCAL_IMPORT", file, `Missing root package ${target}`);
        else graph.get(directory).add(target);
        dependencyReports(zone, classify(target), specifier, file, report);
        const code = localRule(zone, classify(target), target, directory);
        if (code) add(code, file, specifier);
      } else if (
        pure(zone) &&
        !(
          pureStandard.has(specifier) ||
          (specifier === "context" && ["app", "peers"].includes(zone.layer))
        )
      )
        add(
          "GO_PURE_IMPORT",
          file,
          `Not on the pure standard-library allowlist: ${specifier}`,
        );
      else if (zone.kind === "cmd" && !["os"].includes(specifier))
        add("GO_CMD_NOT_THIN", file, specifier);
      // A first path element with a dot marks a third-party module (Go requires
      // one for every non-standard module path); "C" is the cgo pseudo-package.
      else if (
        zone.kind === "launcher" &&
        (specifier === "C" || specifier.split("/")[0].includes("."))
      )
        add("GO_LAUNCHER_DEPENDENCY", file, specifier);
      else if (
        zone.kind === "cli" &&
        (specifier === "C" || specifier.split("/")[0].includes("."))
      )
        add("GO_KIT_DEPENDENCY", file, specifier);
      if (
        zone.kind === "module" &&
        inboundKinds.has(zone.layer) &&
        specifier === `${modulePath}/${envelopeKit}` &&
        (alias === "." || makesRequest(parsed.tokens, alias))
      )
        add(
          "GO_INBOUND_CALL",
          file,
          "Makes an envelope.Request: ask a typed function, not a Method",
        );
      if (
        zone.kind === "framed" &&
        specifier === `${modulePath}/gen/desktop/v1`
      )
        // Without an alias the package goes by the name in its own clause.
        for (const name of alias === "."
          ? ["a dot import"]
          : [alias, ...(alias === "v1" ? ["desktop"] : [])].flatMap((own) => [
              ...selected(parsed.tokens, own),
            ]))
          if (!envelopeNames.has(name))
            add("GO_KIT_DEPENDENCY", file, `${specifier}.${name}`);
    }
    if (zone.kind === "framed")
      for (const { kind, value } of parsed.tokens)
        if (kind === "string" && moduleWord.test(value))
          add("GO_KIT_NAMES_MODULE", file, value);
  }
  const active = new Set();
  const done = new Set();
  const stack = [];
  function visit(node) {
    if (active.has(node)) {
      add(
        "GO_CYCLE",
        node,
        [...stack.slice(stack.indexOf(node)), node].join(" -> "),
      );
      return;
    }
    if (done.has(node)) return;
    active.add(node);
    stack.push(node);
    for (const target of graph.get(node) ?? []) visit(target);
    stack.pop();
    active.delete(node);
    done.add(node);
  }
  for (const node of graph.keys()) visit(node);
  unreachedReports(packages, clauses, edges, add);
  kernelUserReports(packages, clauses, edges, add);
  structureReports(files, bootTestdata, behavior, clauses, tests, report, add);
  contractReports(sources, report);
  portValueReports(sources, report);
  inboundValueReports(sources, report);
  roleReports(sources, report);
  importReports(root, childWorktrees, report);
  const notes = [];
  const named = declaredTypes(parsedFiles);
  for (const file of parsedFiles)
    if (/^apps\/engine\/modules\/[^/]+\/app\//u.test(file.name))
      functionDependencyReports(named, file, add);
  storeNameReports(parsedFiles, report);
  serviceReports(parsedFiles, report, (code, file, detail) =>
    notes.push({ code, file, detail, scope: scopeOf(file) }),
  );
  const result = enforce(root, reports, add, options.write ?? null);
  return {
    module: modulePath,
    go: goVersion,
    productionFiles: production.length,
    testFiles: files.length - production.length,
    violations,
    report: result,
    notes,
  };
}

if (
  process.argv[1] &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)
) {
  try {
    const args = process.argv.slice(2);
    let root = process.cwd();
    let only = null;
    let rule = null;
    for (let i = 0; i < args.length; i++) {
      if (args[i] === "--root" && args[i + 1]) root = args[++i];
      else if (args[i] === "--scope" && args[i + 1]) only = args[++i];
      else if (args[i] === "--rule" && countedCodes.includes(args[i + 1]))
        rule = args[++i];
      else if (!["--json", "--write-baseline", "--admit-new"].includes(args[i]))
        throw new Error(`Unknown or incomplete option: ${args[i]}`);
    }
    // Only an explicit option writes, and only the baseline rows: stale rows
    // are dropped and amounts lowered; --admit-new also adds new findings.
    const writing = args.includes("--write-baseline");
    if (args.includes("--admit-new") && !writing)
      throw new Error("--admit-new requires --write-baseline");
    if (writing && !fs.existsSync(path.join(root, enforcementFile)))
      throw new Error(`--write-baseline requires ${enforcementFile}`);
    const result = checkGoArchitecture(root, {
      write: writing ? { admit: args.includes("--admit-new") } : null,
    });
    const { listed, ...report } = result.report;
    const full = rule ? listed.filter(({ code }) => code === rule) : null;
    if (full) report.listed = full;
    result.report = report;
    if (args.includes("--json"))
      process.stdout.write(`${JSON.stringify(result, null, 2)}\n`);
    else {
      for (const violation of result.violations)
        process.stdout.write(
          `${violation.code} ${violation.file}: ${violation.detail}\n`,
        );
      for (const finding of [...report.findings, ...(full ?? [])])
        if (!only || finding.scope === only)
          process.stdout.write(
            `REPORT ${finding.code} ${finding.file}: ${finding.detail}${finding.amount === undefined ? "" : ` (${finding.amount})`}\n`,
          );
      for (const finding of report.excepted)
        if (!only || finding.scope === only)
          process.stdout.write(
            `EXCEPTED ${finding.code} ${finding.file}: ${finding.detail} (${finding.reason}; removal: ${finding.removal})\n`,
          );
      for (const note of result.notes)
        if (!only || note.scope === only)
          process.stdout.write(
            `NOTE ${note.code} ${note.file}: ${note.detail}\n`,
          );
      process.stdout.write(`\n${enforcement.table(report)}`);
      process.stdout.write(
        `\nADR-0002 report mode: ${report.findings.length} report findings; ${report.excepted.length} excepted; * = migrated scope (blocking); GO_BOOT_LOGIC counts occurrences and excess lines.\n`,
      );
      process.stdout.write(
        `Go architecture: ${result.productionFiles} production files checked; ${result.testFiles} test files named.\n`,
      );
    }
    if (writing) await enforcement.format(root);
    process.exitCode = result.violations.length ? 1 : 0;
  } catch (error) {
    process.stderr.write(`Go architecture check failed: ${error.message}\n`);
    process.exitCode = 1;
  }
}
