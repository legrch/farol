import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import * as prettier from "prettier";
import { describe, expect, it } from "vitest";

const root = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "../..",
);
const checker = path.join(root, "tooling/check-go-architecture.mjs");
const prefix = "github.com/legrch/farol/";
const moduleFile = "module github.com/legrch/farol\n\ngo 1.27.3\n";

type Finding = { code: string; file: string; detail: string };
type Scoped = Finding & { scope: string; amount?: number };

type Report = {
  productionFiles: number;
  testFiles: number;
  violations: Finding[];
  notes: Scoped[];
  report: {
    mode: "report";
    source: string | null;
    migrated: Record<string, string[]>;
    findings: Scoped[];
    excepted: (Scoped & { reason: string; removal: string })[];
    counts: Record<string, Record<string, number>>;
  };
};

// These are source/import-graph fixtures, not compiler, platform-selection or
// native-host evidence. Each runs the actual executable against a fresh root.
function check(
  files: Record<string, string>,
  withModule = true,
  symlinks: Record<string, string> = {},
) {
  const directory = fs.mkdtempSync(
    path.join(os.tmpdir(), "farol-go-architecture-"),
  );
  try {
    if (withModule)
      fs.writeFileSync(path.join(directory, "go.mod"), moduleFile);
    for (const [name, source] of Object.entries(files)) {
      const destination = path.join(directory, name);
      fs.mkdirSync(path.dirname(destination), { recursive: true });
      fs.writeFileSync(destination, source);
    }
    for (const [name, target] of Object.entries(symlinks)) {
      const destination = path.join(directory, name);
      fs.mkdirSync(path.dirname(destination), { recursive: true });
      fs.symlinkSync(target, destination);
    }
    const result = spawnSync(
      process.execPath,
      [checker, "--root", directory, "--json"],
      { cwd: root, encoding: "utf8" },
    );
    expect(result.error).toBeUndefined();
    expect(result.stderr).toBe("");
    return {
      status: result.status,
      report: JSON.parse(result.stdout) as Report,
    };
  } finally {
    fs.rmSync(directory, { recursive: true, force: true });
  }
}

function source(specifier?: string) {
  return `package fixture\n${specifier ? `import _ "${specifier}"\n` : ""}`;
}

function edge(from: string, to: string) {
  return check({
    [`${from}/policy.go`]: source(prefix + to),
    [`${to}/contract.go`]: source(),
  });
}

function denied(result: ReturnType<typeof check>, code: string, file?: string) {
  expect(result.status, JSON.stringify(result.report)).toBe(1);
  expect(result.report.violations).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ code, ...(file ? { file } : {}) }),
    ]),
  );
}

describe("the executable root Go architecture boundary", () => {
  it("owns only the fixed Dev launcher utility and denies application imports", () => {
    const valid = check({
      "cmd/dev/main.go": source("golang.org/x/sys/unix"),
    });
    expect(valid.status).toBe(0);
    for (const target of [
      "apps/engine/boot",
      "apps/engine/modules/computer/inbound/peers/workspace",
      "pkg/ipc",
    ]) {
      denied(edge("cmd/dev", target), "GO_DEV_TOOL_DEPENDENCY");
    }
    denied(
      check({ "cmd/anotherhelper/main.go": source("os") }),
      "GO_UNCLASSIFIED",
    );
  });
  it("admits an alias for a domain package only beside another of its name", () => {
    const domain = "apps/engine/modules/chat/domain";
    const other = "apps/engine/modules/task/domain";
    const user = "apps/engine/modules/chat/app/services/turn/turn_test.go";
    const packages = {
      [`${domain}/errors.go`]: "package domain\n",
      [`${other}/errors.go`]: "package domain\n",
    };
    const importing = (...lines: string[]) =>
      check({
        ...packages,
        [user]: `package turn\nimport (\n${lines.join("\n")}\n)\n`,
      }).report.violations.filter(({ code }) => code === "GO_DOMAIN_ALIAS");
    expect(importing(`chatdomain "${prefix}${domain}"`)).toEqual([
      expect.objectContaining({ file: user }),
    ]);
    expect(
      importing(
        `chatdomain "${prefix}${domain}"`,
        `taskdomain "${prefix}${other}"`,
      ),
    ).toEqual([]);
    expect(importing(`"${prefix}${domain}"`)).toEqual([]);
  });
  it("keeps the packaged app to the standard library and its own composition root", () => {
    const launcher = "apps/engine/cmd/launcher";
    expect(
      check({ [`${launcher}/main.go`]: source("syscall") }).report.violations,
    ).toEqual([]);
    expect(
      check({
        [`${launcher}/main.go`]: source(prefix + "apps/engine/boot/launcher"),
        "apps/engine/boot/launcher/launcher.go": "package launcher\n",
      }).status,
    ).toBe(0);
    for (const target of [
      "apps/engine/boot",
      "apps/engine/boot/container",
      "apps/engine/modules/release/inbound/cli/launcher",
      "apps/engine/modules/release/infra/clients/desktop",
      "apps/engine/modules/release/inbound/peers/release",
      "pkg/limit",
      "apps/engine/kernel/domain/digest",
    ])
      denied(edge(launcher, target), "GO_LAUNCHER_DEPENDENCY");
    denied(
      check({ [`${launcher}/main.go`]: source("golang.org/x/sys/unix") }),
      "GO_LAUNCHER_DEPENDENCY",
    );
    denied(check({ "cmd/launcher/main.go": source("os") }), "GO_ENGINE_ROOT");
  });
  it("limits the launcher assembly to desktop supervision and its clients", () => {
    const assembly = "apps/engine/boot/launcher";
    const file = `${assembly}/launcher.go`;
    const command = "github.com/legrch/netgex/command";
    const cli = "apps/engine/modules/release/inbound/cli/launcher";
    const wired = [
      cli,
      "apps/engine/modules/release/infra/clients/desktop",
      "apps/engine/modules/release/infra/clients/sparkle",
      "apps/engine/modules/release/app/services/supervise",
      "pkg/assembly",
      "pkg/clock",
    ];
    expect(
      check({
        [file]: `package launcher\nimport (${wired.map((target) => JSON.stringify(prefix + target)).join("; ")}; "${command}")\n`,
        ...Object.fromEntries(
          wired.map((target) => [
            `${target}/${path.basename(target)}.go`,
            `package ${path.basename(target)}\n`,
          ]),
        ),
      }).report.violations,
    ).toEqual([]);
    for (const target of [
      "apps/engine/boot",
      "apps/engine/boot/container",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/release/infra/clients/other",
      "pkg/limit",
    ])
      denied(edge(assembly, target), "GO_LAUNCHER_DEPENDENCY");
    for (const specifier of [
      "os",
      "C",
      "golang.org/x/sys/unix",
      "github.com/legrch/netgex/rpc",
    ])
      denied(check({ [file]: source(specifier) }), "GO_LAUNCHER_DEPENDENCY");
    expect(
      reportsOf(
        { [`${assembly}/other.go`]: "package launcher\n" },
        "GO_BOOT_FILE",
      ),
    ).toHaveLength(1);
  });
  it("checks production Go in the real checkout during the existing test gate", () => {
    const result = spawnSync(
      process.execPath,
      [checker, "--root", root, "--json"],
      {
        cwd: root,
        encoding: "utf8",
      },
    );
    expect(result.error).toBeUndefined();
    expect(result.stderr).toBe("");
    expect(result.status, result.stdout).toBe(0);
    expect((JSON.parse(result.stdout) as Report).violations).toEqual([]);
  });
  it("lets only boot assemble components and use its containers", () => {
    for (const from of ["apps/engine/boot", "apps/engine/boot/container"])
      expect(edge(from, "pkg/assembly").status, from).toBe(0);
    for (const from of [
      "apps/engine/modules/chat/infra/client",
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "pkg/limit",
      "pkg/server",
      "pkg/pipe",
    ])
      denied(edge(from, "pkg/assembly"), "GO_ASSEMBLY_IMPORT");
    expect(edge("apps/engine/boot", "apps/engine/boot/container").status).toBe(
      0,
    );
    denied(
      edge("apps/engine/cmd/farol", "apps/engine/boot/container"),
      "GO_CONTAINER_IMPORT",
    );
    denied(
      edge(
        "apps/engine/modules/chat/inbound/cli/recovery",
        "apps/engine/boot/container",
      ),
      "GO_MODULE_TO_BOOT",
    );
    denied(
      edge("pkg/server", "apps/engine/boot/container"),
      "GO_KIT_DEPENDENCY",
    );
  });
  it("makes boot write every Deps inside complete", () => {
    const file = "apps/engine/boot/container/chat.go";
    const built = (source: string) =>
      check({
        [file]: `package container\n${source}\n`,
      }).report.violations.filter(({ code }) => code === "GO_UNCHECKED_PARTS");
    const wire = (body: string) => built(`func wire() {\n${body}\n}`);
    for (const refused of [
      "chat.New(chat.Deps{Gate: gate})",
      "chat.NewEmpty(scope, &chat.Deps{})",
      "chat.New[Parts](chat.Deps[Parts]{})",
      "chat.New(wrap(chat.Deps{}))",
      "chat.New(other.complete(chat.Deps{}))",
      "outer.New(complete(outer.Deps{Log: inner.Deps{}}))",
      "return chat.Deps{}",
      "return &chat.Deps[Parts]{}",
      "return []chat.Deps{{}}",
      "Write(chat.Deps{})",
      "deps := chat.Deps{}\nchat.New(deps)",
      "deps := chat.Deps{}\nBind(&deps)\nreturn complete(deps)",
      "var deps = chat.Deps{}\ndeps.Gate = gate\nreturn deps",
      "deps := chat.Deps{}\nchat.New(other.deps, deps.Gate)",
      "deps := chat.Deps{}\nchat.New(complete(deps))",
      "deps := chat.Deps{}\nif ok {\nreturn chat.New(complete(deps))\n}\nreturn chat.New(deps)",
      "chat.New(complete(&chat.Deps{}))",
      "return assembly.Complete(&chat.Deps{})",
    ])
      expect(wire(refused), refused).toEqual([
        expect.objectContaining({ file }),
      ]);
    expect(built("var shared = chat.Deps{}")).toHaveLength(1);
    for (const accepted of [
      "chat.New(complete(chat.Deps{Gate: gate}))",
      "chat.New(ctx, assembly.Complete(chat.Deps[Parts]{}), slot)",
      "return complete(outer.Deps{Log: complete(inner.Deps{})})",
      "deps := complete(chat.Deps{})\nchat.New(deps)",
      "// chat.New(chat.Deps{})",
      'log("chat.New(chat.Deps{})")',
    ])
      expect(wire(accepted), accepted).toEqual([]);
    expect(built("func Role() chat.Deps {\n}")).toEqual([]);
    expect(built("func Role() (int, *chat.Deps) {\n}")).toEqual([]);
    const literal = "package fixture\nfunc wire() { chat.New(chat.Deps{}) }\n";
    expect(
      check({ "apps/engine/modules/chat/app/services/turn/create.go": literal })
        .report.violations,
    ).not.toContainEqual(
      expect.objectContaining({ code: "GO_UNCHECKED_PARTS" }),
    );
  });
  it("checks a representative K0 root without needing Go installed", () => {
    const result = check({
      "apps/engine/cmd/farol/main.go": source(prefix + "apps/engine/boot"),
      "apps/engine/boot/main.go": source(prefix + "pkg/server"),
      "pkg/server/server.go": source(prefix + "pkg/ipc"),
      "apps/engine/modules/task/inbound/peers/task/server.go": source(
        prefix + "apps/engine/modules/task/app/services/task",
      ),
      "apps/engine/modules/task/app/services/task/create.go": source(
        prefix + "apps/engine/modules/task/domain/task",
      ),
      "apps/engine/modules/task/domain/task/task.go": source(
        prefix + "apps/engine/kernel/domain/opaque",
      ),
      "apps/engine/modules/task/infra/peers/computer/client.go": source(
        prefix + "apps/engine/modules/computer/inbound/peers/workspace",
      ),
      "apps/engine/modules/computer/inbound/peers/workspace/server.go": source(
        prefix + "apps/engine/kernel/domain/opaque",
      ),
      "apps/engine/kernel/domain/opaque/opaque.go": source(),
      "apps/engine/kernel/app/pkg/clock/clock.go": source(
        prefix + "apps/engine/kernel/domain/opaque",
      ),
      "pkg/clock/clock.go": source("time"),
      "apps/engine/modules/chat/infra/client/client.go": source(
        "example.org/provider/sdk",
      ),
      "apps/engine/modules/release/infra/repos/release/repo.go": source("os"),
      "pkg/ipc/frame.go": source("io"),
      "gen/desktop/v1/types.go": source("encoding/json"),
      "apps/engine/modules/task/domain/task/task_test.go": source("os"),
    });
    expect(result.status, JSON.stringify(result.report)).toBe(0);
    expect(result.report.productionFiles).toBe(15);
    expect(result.report.testFiles).toBe(1);
  });

  it("allows an independent contract adapter to delegate through context", () => {
    const result = check({
      "apps/engine/modules/computer/inbound/peers/workspace/server.go": `package fixture\nimport ("context"; _ "${prefix}apps/engine/modules/computer/app/services/workspace")\n`,
      "apps/engine/modules/computer/app/services/workspace/service.go":
        source("context"),
    });
    expect(result.status, JSON.stringify(result.report)).toBe(0);
  });

  const allowed = [
    [
      "apps/engine/modules/chat/domain/turn",
      "apps/engine/modules/chat/domain/id",
    ],
    [
      "apps/engine/modules/chat/domain/turn",
      "apps/engine/kernel/domain/opaque",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "apps/engine/modules/chat/app/ports/client",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "apps/engine/modules/chat/app/ports/capability",
    ],
    [
      "apps/engine/modules/chat/infra/repos/turn",
      "apps/engine/modules/chat/app/ports/repo",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "apps/engine/modules/chat/app/capabilities/guard",
    ],
    [
      "apps/engine/modules/chat/app/capabilities/guard",
      "apps/engine/kernel/app/pkg/clock",
    ],
    [
      "apps/engine/modules/chat/infra/peers/task",
      "apps/engine/modules/task/inbound/peers/task",
    ],
    [
      "apps/engine/modules/chat/inbound/peers/turn",
      "apps/engine/kernel/domain/opaque",
    ],
    [
      "apps/engine/modules/chat/inbound/peers/turn",
      "apps/engine/modules/chat/domain/turn",
    ],
    [
      "apps/engine/modules/chat/inbound/peers/turn",
      "apps/engine/modules/chat/app/services/turn",
    ],
    ["apps/engine/kernel/app/pkg/clock", "apps/engine/kernel/domain/opaque"],
    // ADR-0002 shared code: flat kits serve infrastructure, adapters and kits.
    ["apps/engine/modules/chat/infra/client", "pkg/limit"],
    ["apps/engine/modules/chat/infra/peers", "pkg/limit"],
    ["pkg/server", "pkg/limit"],
    ["pkg/limit", "apps/engine/kernel/domain/digest"],
    ["pkg/limit", "apps/engine/kernel/app/pkg/clock"],
    ["pkg/limit", "pkg/clock"],
    ["pkg/limit", "pkg/ipc"],
    [
      "apps/engine/modules/chat/domain/turn",
      "apps/engine/kernel/domain/digest",
    ],
    [
      "apps/engine/modules/chat/inbound/peers/turn",
      "apps/engine/kernel/domain/digest",
    ],
    // The typed adapter of a module.
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/modules/chat/inbound/peers/turn",
    ],
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/modules/chat/app/services/turn",
    ],
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/modules/chat/domain/turn",
    ],
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/kernel/domain/digest",
    ],
    ["apps/engine/modules/chat/inbound/rpc/turn", "pkg/limit"],
    ["apps/engine/modules/chat/inbound/rpc/turn", "pkg/ipc"],
    ["apps/engine/modules/chat/inbound/rpc/turn", "gen/desktop/v1"],
    ["apps/engine/modules/chat/inbound/rpc/turn", "pkg/server"],
    ["apps/engine/boot", "apps/engine/modules/chat/inbound/rpc/turn"],
    // ADR-0003 module-owned command adapter: own contracts/app/domain, kernel
    // domain/app, kits, pkg/ipc, the generated wire and the command kit.
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/chat/inbound/peers/turn",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/chat/app/services/turn",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/chat/app/ports/client",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/chat/domain/turn",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/kernel/domain/digest",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/kernel/app/pkg/clock",
    ],
    ["apps/engine/modules/chat/inbound/cli/recovery", "pkg/limit"],
    ["apps/engine/modules/chat/inbound/cli/recovery", "pkg/ipc"],
    ["apps/engine/modules/chat/inbound/cli/recovery", "gen/desktop/v1"],
    ["apps/engine/modules/chat/inbound/cli/recovery", "pkg/pipe"],
    ["apps/engine/boot", "apps/engine/modules/chat/inbound/cli/recovery"],
    // The command kit: boot and module command adapters (ADR-0003) import it;
    // it imports kits and the kernel domain (and the standard library, checked
    // separately below).
    ["apps/engine/boot", "pkg/pipe"],
    ["pkg/pipe", "pkg/limit"],
    ["pkg/pipe", "apps/engine/kernel/domain/digest"],
  ] as const;
  for (const [from, to] of allowed)
    it(`accepts ${from} -> ${to}`, () => {
      const result = edge(from, to);
      expect(result.status, JSON.stringify(result.report)).toBe(0);
    });

  const forbidden = [
    [
      "apps/engine/modules/chat/domain/turn",
      "apps/engine/modules/chat/infra/client",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/domain/turn",
      "apps/engine/kernel/app/pkg/clock",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "apps/engine/modules/chat/infra/client",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "pkg/server",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "apps/engine/boot",
      "GO_MODULE_TO_BOOT",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "pkg/ipc",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "gen/desktop/v1",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "apps/engine/modules/chat/app/services/slot",
      "GO_SERVICE_DEPENDENCY",
    ],
    [
      "apps/engine/modules/chat/infra/client",
      "apps/engine/boot",
      "GO_MODULE_TO_BOOT",
    ],
    [
      "apps/engine/modules/chat/infra/client",
      "apps/engine/kernel/infra/peers",
      "GO_MODULE_TO_KERNEL_INFRA",
    ],
    [
      "apps/engine/modules/chat/infra/client",
      "apps/engine/modules/task/inbound/peers/task",
      "GO_CROSS_MODULE",
    ],
    [
      "apps/engine/modules/chat/infra/peers/task",
      "apps/engine/modules/task/app/services/task",
      "GO_CROSS_MODULE",
    ],
    [
      "apps/engine/modules/chat/infra/peers/task",
      "apps/engine/modules/task/domain/task",
      "GO_CROSS_MODULE",
    ],
    [
      "apps/engine/modules/chat/infra/peers/task",
      "apps/engine/modules/task/infra/client",
      "GO_CROSS_MODULE",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "apps/engine/modules/task/inbound/peers/task",
      "GO_CROSS_MODULE",
    ],
    [
      "apps/engine/kernel/domain/opaque",
      "apps/engine/modules/task/domain/task",
      "GO_KERNEL_TO_MODULE",
    ],
    [
      "apps/engine/kernel/app/pkg/clock",
      "apps/engine/kernel/infra/peers",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/kernel/infra/clock",
      "apps/engine/modules/task/inbound/peers/task",
      "GO_KERNEL_TO_MODULE",
    ],
    [
      "apps/engine/kernel/infra/peers/task",
      "apps/engine/modules/task/inbound/peers/task",
      "GO_KERNEL_TO_MODULE",
    ],
    [
      "apps/engine/kernel/infra/peers/task",
      "apps/engine/modules/task/inbound/peers/task/extra",
      "GO_KERNEL_TO_MODULE",
    ],
    [
      "apps/engine/kernel/infra/peers/task",
      "apps/engine/modules/task/domain/task",
      "GO_KERNEL_TO_MODULE",
    ],
    [
      "apps/engine/cmd/farol",
      "apps/engine/modules/task/app/services/task",
      "GO_CMD_NOT_THIN",
    ],
    [
      "gen/desktop/v1",
      "apps/engine/modules/task/inbound/peers/task",
      "GO_GENERATED_DEPENDENCY",
    ],
    // ADR-0002 shared code: kits stay out of pure layers and import no owner.
    ["apps/engine/modules/chat/domain/turn", "pkg/limit", "GO_LAYER_DIRECTION"],
    [
      "apps/engine/modules/chat/app/services/turn",
      "pkg/limit",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/app/ports/client",
      "pkg/limit",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/inbound/peers/turn",
      "pkg/limit",
      "GO_CONTRACT_LEAK",
    ],
    [
      "apps/engine/modules/chat/inbound/peers/turn",
      "apps/engine/kernel/app/pkg/clock",
      "GO_CONTRACT_LEAK",
    ],
    ["apps/engine/kernel/domain/digest", "pkg/limit", "GO_LAYER_DIRECTION"],
    ["apps/engine/kernel/app/pkg/clock", "pkg/limit", "GO_LAYER_DIRECTION"],
    ["apps/engine/kernel/infra/peers", "pkg/limit", "GO_LAYER_DIRECTION"],
    [
      "pkg/limit",
      "apps/engine/modules/chat/inbound/peers/turn",
      "GO_KIT_DEPENDENCY",
    ],
    ["pkg/limit", "apps/engine/boot", "GO_KIT_DEPENDENCY"],
    ["pkg/limit", "pkg/server", "GO_KIT_DEPENDENCY"],
    ["pkg/limit", "gen/desktop/v1", "GO_KIT_DEPENDENCY"],
    ["pkg/limit", "apps/engine/kernel/infra/peers", "GO_KIT_DEPENDENCY"],
    ["pkg/ipc", "pkg/limit", "GO_IPC_DEPENDENCY"],
    ["apps/engine/cmd/farol", "pkg/limit", "GO_CMD_NOT_THIN"],
    ["pkg/server", "apps/engine/kernel/infra/peers", "GO_KIT_DEPENDENCY"],
    // The typed adapter: its own peers, app and domain only.
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/modules/chat/infra/client",
      "GO_RPC_DEPENDENCY",
    ],
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/modules/chat/inbound/rpc/slot",
      "GO_RPC_DEPENDENCY",
    ],
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/boot",
      "GO_MODULE_TO_BOOT",
    ],
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/modules/task/inbound/peers/task",
      "GO_CROSS_MODULE",
    ],
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/kernel/infra/peers",
      "GO_MODULE_TO_KERNEL_INFRA",
    ],
    [
      "apps/engine/modules/chat/infra/client",
      "apps/engine/modules/chat/inbound/rpc/turn",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "apps/engine/modules/chat/inbound/rpc/turn",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/inbound/peers/turn",
      "apps/engine/modules/chat/inbound/rpc/turn",
      "GO_CONTRACT_LEAK",
    ],
    [
      "pkg/server",
      "apps/engine/modules/chat/inbound/rpc/turn",
      "GO_KIT_DEPENDENCY",
    ],
    // ADR-0003 command adapter: never its own infra, another module, an rpc
    // or command package, a framed kit, kernel infrastructure, boot or cmd.
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/chat/infra/client",
      "GO_COMMAND_DEPENDENCY",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/chat/infra/peers",
      "GO_COMMAND_DEPENDENCY",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/chat/inbound/rpc/turn",
      "GO_COMMAND_DEPENDENCY",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/chat/inbound/cli/inspection",
      "GO_COMMAND_DEPENDENCY",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/chat/inbound/cli/recovery/shared",
      "GO_COMMAND_DEPENDENCY",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "pkg/server",
      "GO_COMMAND_DEPENDENCY",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/task/inbound/peers/task",
      "GO_CROSS_MODULE",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/task/inbound/cli/launcher",
      "GO_CROSS_MODULE",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/boot",
      "GO_MODULE_TO_BOOT",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/cmd/farol",
      "GO_MODULE_TO_BOOT",
    ],
    [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/kernel/infra/peers",
      "GO_MODULE_TO_KERNEL_INFRA",
    ],
    // Nothing but boot imports a command adapter in production code.
    [
      "apps/engine/modules/chat/domain/turn",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/app/services/turn",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/inbound/peers/turn",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_CONTRACT_LEAK",
    ],
    [
      "apps/engine/modules/chat/infra/client",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/infra/peers",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_RPC_DEPENDENCY",
    ],
    [
      "apps/engine/modules/task/domain/task",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_CROSS_MODULE",
    ],
    [
      "apps/engine/modules/task/infra/peers/chat",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_CROSS_MODULE",
    ],
    [
      "pkg/server",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_KIT_DEPENDENCY",
    ],
    [
      "pkg/pipe",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_KIT_DEPENDENCY",
    ],
    [
      "pkg/limit",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_KIT_DEPENDENCY",
    ],
    [
      "apps/engine/kernel/domain/digest",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_KERNEL_TO_MODULE",
    ],
    [
      "apps/engine/kernel/infra/peers",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_KERNEL_TO_MODULE",
    ],
    [
      "pkg/ipc",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_IPC_DEPENDENCY",
    ],
    [
      "gen/desktop/v1",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_GENERATED_DEPENDENCY",
    ],
    [
      "apps/engine/cmd/farol",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "GO_CMD_NOT_THIN",
    ],
    // The command kit stays closed to every other module layer; only boot and a
    // command adapter import it.
    [
      "apps/engine/modules/chat/app/capabilities/guard",
      "pkg/pipe",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/app/ports/client",
      "pkg/pipe",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/infra/peers/task",
      "pkg/pipe",
      "GO_LAYER_DIRECTION",
    ],
    [
      "pkg/pipe",
      "apps/engine/modules/chat/inbound/peers/turn",
      "GO_KIT_DEPENDENCY",
    ],
    [
      "pkg/pipe",
      "apps/engine/modules/chat/app/services/turn",
      "GO_KIT_DEPENDENCY",
    ],
    ["pkg/pipe", "apps/engine/modules/chat/infra/client", "GO_KIT_DEPENDENCY"],
    // No other kit, kernel or generated code imports the command kit, and it reaches
    // only kits and the kernel domain.
    ["apps/engine/modules/chat/domain/turn", "pkg/pipe", "GO_LAYER_DIRECTION"],
    [
      "apps/engine/modules/chat/app/services/turn",
      "pkg/pipe",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/chat/inbound/peers/turn",
      "pkg/pipe",
      "GO_CONTRACT_LEAK",
    ],
    ["apps/engine/modules/chat/infra/client", "pkg/pipe", "GO_LAYER_DIRECTION"],
    ["apps/engine/modules/chat/infra/peers", "pkg/pipe", "GO_LAYER_DIRECTION"],
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "pkg/pipe",
      "GO_RPC_DEPENDENCY",
    ],
    ["pkg/limit", "pkg/pipe", "GO_KIT_DEPENDENCY"],
    ["apps/engine/kernel/domain/digest", "pkg/pipe", "GO_LAYER_DIRECTION"],
    ["pkg/ipc", "pkg/pipe", "GO_IPC_DEPENDENCY"],
    ["gen/desktop/v1", "pkg/pipe", "GO_GENERATED_DEPENDENCY"],
    ["apps/engine/cmd/farol", "pkg/pipe", "GO_CMD_NOT_THIN"],
    ["pkg/server", "pkg/pipe", "GO_KIT_DEPENDENCY"],
    ["pkg/pipe", "apps/engine/boot", "GO_KIT_DEPENDENCY"],
    ["pkg/pipe", "pkg/server", "GO_KIT_DEPENDENCY"],
    [
      "pkg/pipe",
      "apps/engine/modules/task/inbound/peers/task",
      "GO_KIT_DEPENDENCY",
    ],
    ["pkg/pipe", "apps/engine/modules/task/domain/task", "GO_KIT_DEPENDENCY"],
    [
      "pkg/pipe",
      "apps/engine/modules/chat/inbound/rpc/turn",
      "GO_KIT_DEPENDENCY",
    ],
    ["pkg/pipe", "apps/engine/kernel/app/pkg/clock", "GO_KIT_DEPENDENCY"],
    ["pkg/pipe", "apps/engine/kernel/infra/peers", "GO_KIT_DEPENDENCY"],
    ["pkg/pipe", "pkg/ipc", "GO_KIT_DEPENDENCY"],
    ["pkg/pipe", "gen/desktop/v1", "GO_KIT_DEPENDENCY"],
  ] as const;
  for (const [from, to, code] of forbidden)
    it(`rejects ${from} -> ${to}`, () =>
      denied(edge(from, to), code, `${from}/policy.go`));

  const rpcLibraries = [
    "github.com/legrch/netgex/rpc",
    "github.com/legrch/netgex/errx",
    "connectrpc.com/connect/v2",
    "google.golang.org/protobuf/proto",
  ];
  it("lets a module's rpc adapter reach its own use cases and the call libraries", () => {
    for (const target of [
      "apps/engine/modules/computer/inbound/peers/workspace",
      "apps/engine/modules/computer/app/services/workspace",
      "apps/engine/modules/computer/domain/authority",
      "gen/computer/v1",
      "gen/desktop/v1",
      "pkg/server",
      "pkg/ipc",
    ])
      expect(
        edge("apps/engine/modules/computer/inbound/rpc/workspace", target)
          .status,
        target,
      ).toBe(0);
    for (const from of [
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "apps/engine/boot/container",
    ])
      for (const library of rpcLibraries)
        expect(
          check({ [`${from}/chat.go`]: source(library) }).report.violations,
          `${from} -> ${library}`,
        ).toEqual([]);
    expect(
      edge(
        "apps/engine/boot/container",
        "apps/engine/modules/computer/inbound/rpc/workspace",
      ).status,
    ).toBe(0);
  });
  it("lets a job reach its own use cases and no infrastructure", () => {
    const job = "apps/engine/modules/release/inbound/jobs/versions";
    for (const target of [
      "apps/engine/modules/release/app/services/versions",
      "apps/engine/modules/release/domain/versions",
      "apps/engine/kernel/app/pkg/clock",
      "pkg/limit",
    ])
      expect(edge(job, target).status, target).toBe(0);
    for (const target of [
      "apps/engine/modules/release/infra/repos/versions",
      "apps/engine/modules/release/inbound/cli/launcher",
      "gen/desktop/v1",
    ])
      denied(edge(job, target), "GO_LAYER_DIRECTION");
    denied(
      edge("apps/engine/modules/release/infra/repos/versions", job),
      "GO_LAYER_DIRECTION",
    );
  });
  it("keeps the call libraries out of every other layer", () => {
    for (const from of [
      "apps/engine/modules/computer/domain/authority",
      "apps/engine/modules/computer/app/services/workspace",
      "apps/engine/modules/computer/app/ports/client",
      "apps/engine/modules/computer/app/capabilities/fence",
      "apps/engine/modules/computer/inbound/peers/workspace",
      "apps/engine/modules/computer/infra/filesystem",
      "apps/engine/modules/computer/inbound/cli/launch",
      "pkg/server",
      "pkg/pipe",
      "pkg/limit",
      "pkg/ipc",
      "apps/engine/kernel/domain/digest",
      "gen/desktop/v1",
      "cmd/dev",
      "apps/engine/cmd/farol",
    ])
      for (const library of rpcLibraries)
        denied(
          check({ [`${from}/policy.go`]: source(library) }),
          "GO_RPC_IMPORT",
          `${from}/policy.go`,
        );
  });
  it("gives the library's table of commands to boot and the command adapters alone", () => {
    const library = "github.com/legrch/netgex/command";
    for (const from of [
      "apps/engine/boot",
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/computer/inbound/cli/launch",
    ])
      expect(
        check({ [`${from}/policy.go`]: source(library) }).report.violations,
        from,
      ).toEqual([]);
    for (const from of [
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "apps/engine/modules/computer/domain/authority",
      "apps/engine/modules/computer/app/services/workspace",
      "apps/engine/modules/computer/app/ports/client",
      "apps/engine/modules/computer/inbound/peers/workspace",
      "apps/engine/modules/computer/infra/filesystem",
      "pkg/pipe",
      "pkg/server",
      "pkg/limit",
      "pkg/ipc",
      "apps/engine/kernel/domain/digest",
      "gen/computer/v1",
      "gen/desktop/v1",
      "cmd/dev",
      "apps/engine/cmd/farol",
    ])
      denied(
        check({ [`${from}/policy.go`]: source(library) }),
        "GO_RPC_IMPORT",
        `${from}/policy.go`,
      );
  });
  it("refuses a table of commands of its own", () => {
    for (const file of ["pkg/command/command.go", "pkg/command/table.go"])
      denied(check({ [file]: source("io") }), "GO_UNCLASSIFIED", file);
  });
  it("admits no server, telemetry or transport of the call libraries", () => {
    for (const from of [
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "apps/engine/boot/container",
      "gen/computer/v1",
    ])
      for (const library of [
        "github.com/legrch/netgex",
        "github.com/legrch/netgex/server",
        "github.com/legrch/netgex/transports/mcp",
        "connectrpc.com/connect/v2/connecthttp",
        "connectrpc.com/connect/v2/connectinprocess",
      ])
        denied(
          check({ [`${from}/chat.go`]: source(library) }),
          "GO_RPC_IMPORT",
        );
  });
  for (const [from, to, code] of [
    [
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "apps/engine/boot",
      "GO_MODULE_TO_BOOT",
    ],
    [
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "apps/engine/modules/computer/infra/filesystem",
      "GO_RPC_DEPENDENCY",
    ],
    [
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "apps/engine/modules/computer/inbound/rpc/settings",
      "GO_RPC_DEPENDENCY",
    ],
    [
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "pkg/pipe",
      "GO_RPC_DEPENDENCY",
    ],
    [
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "gen/task/v1",
      "GO_RPC_DEPENDENCY",
    ],
    [
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "apps/engine/modules/chat/inbound/peers/turn",
      "GO_CROSS_MODULE",
    ],
    [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "GO_CROSS_MODULE",
    ],
    [
      "apps/engine/modules/computer/domain/authority",
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/computer/app/services/workspace",
      "gen/computer/v1",
      "GO_LAYER_DIRECTION",
    ],
    [
      "apps/engine/modules/computer/inbound/peers/workspace",
      "gen/computer/v1",
      "GO_CONTRACT_LEAK",
    ],
    [
      "apps/engine/modules/computer/infra/filesystem",
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "GO_LAYER_DIRECTION",
    ],
    [
      "pkg/server",
      "apps/engine/modules/computer/inbound/rpc/workspace",
      "GO_KIT_DEPENDENCY",
    ],
    ["pkg/server", "gen/computer/v1", "GO_KIT_DEPENDENCY"],
    ["gen/computer/v1", "gen/desktop/v1", "GO_GENERATED_DEPENDENCY"],
    ["gen/computer/v1", "gen/task/v1", "GO_GENERATED_DEPENDENCY"],
    ["gen/desktop/v1", "gen/computer/v1", "GO_GENERATED_DEPENDENCY"],
  ] as const)
    it(`rejects ${from} -> ${to}`, () =>
      denied(edge(from, to), code, `${from}/policy.go`));
  it("gives the kit of a typed call to boot and the typed adapters alone", () => {
    const kit = "pkg/invocation";
    for (const library of rpcLibraries)
      expect(
        check({ [`${kit}/invocation.go`]: source(library) }).report.violations,
        library,
      ).toEqual([]);
    denied(
      check({
        [`${kit}/invocation.go`]: source("github.com/legrch/netgex/command"),
      }),
      "GO_RPC_IMPORT",
    );
    for (const from of [
      "apps/engine/boot/container",
      "apps/engine/modules/chat/inbound/rpc/archive",
    ])
      expect(edge(from, kit).status, from).toBe(0);
    for (const from of [
      "apps/engine/modules/chat/inbound/cli/recovery",
      "apps/engine/modules/chat/infra/client",
      "apps/engine/modules/chat/app/services/turn",
      "apps/engine/modules/chat/inbound/peers/turn",
      "apps/engine/modules/chat/domain/turn",
      "pkg/server",
      "pkg/limit",
      "gen/desktop/v1",
    ])
      denied(edge(from, kit), "GO_RPC_IMPORT", `${from}/policy.go`);
    for (const to of [
      "gen/method/v1",
      "gen/desktop/v1",
      "pkg/envelope",
      "pkg/ipc",
    ])
      expect(edge(kit, to).status, to).toBe(0);
    for (const to of [
      "gen/chat/v1",
      "apps/engine/modules/chat/inbound/rpc/archive",
      "apps/engine/modules/chat/inbound/peers/turn",
      "apps/engine/boot/container",
    ])
      denied(edge(kit, to), "GO_KIT_DEPENDENCY", `${kit}/policy.go`);
  });
  it("lets every typed contract name its methods in one way", () => {
    expect(edge("gen/chat/v1", "gen/method/v1").status).toBe(0);
    for (const [from, to, code] of [
      ["gen/method/v1", "gen/chat/v1", "GO_GENERATED_DEPENDENCY"],
      ["pkg/envelope", "gen/method/v1", "GO_KIT_DEPENDENCY"],
      [
        "apps/engine/modules/chat/app/services/turn",
        "gen/method/v1",
        "GO_LAYER_DIRECTION",
      ],
    ] as const)
      denied(edge(from, to), code, `${from}/policy.go`);
    denied(
      check({ "gen/method/v1/methodv1connect/name.go": source() }),
      "GO_UNCLASSIFIED",
    );
  });
  it("admits no transport, at the root or in shared code", () => {
    for (const directory of [
      "transport/rpc",
      "transport/desktop",
      "transport/cli",
      "pkg/transport",
      "pkg/rpc",
      "apps/engine/kernel/domain/transport",
      "apps/engine/kernel/infra/transport",
    ])
      denied(
        check({ [`${directory}/server.go`]: source() }),
        "GO_UNCLASSIFIED",
        `${directory}/server.go`,
      );
  });
  it("lets an inbound adapter pass a request on and never make one", () => {
    const from = "apps/engine/modules/computer/inbound/rpc/audit";
    const file = `${from}/lookup.go`;
    const asked = (body: string, alias = "") =>
      check({
        [file]: `package audit\nimport ${alias} "${prefix}pkg/envelope"\n${body}\n`,
        "pkg/envelope/envelope.go": "package envelope\n",
      });
    for (const [body, alias] of [
      ["func f(m envelope.Method) { m.Handle(nil, envelope.Request{}) }"],
      ["func f(m kit.Method) { m.Handle(nil, kit.Request{Body: nil}) }", "kit"],
      ["var all = []envelope.Request{{}}"],
      ["func f() { r := new(envelope.Request); _ = r }"],
      ["func f() { var r envelope.Request; _ = r }"],
      ["func f() { var a, b envelope.Request; _, _ = a, b }"],
      [
        "func f(m envelope.Method) { var (\n n int\n r envelope.Request\n)\n r.Body = nil; m.Handle(nil, r) }",
      ],
      ["func f(n int) { if (n > 0) { g(&envelope.Request{}) } }"],
      ["func f(m Method) { m.Handle(nil, Request{}) }", "."],
    ] as const)
      denied(asked(body, alias), "GO_INBOUND_CALL", file);
    for (const passes of [
      "func f(m envelope.Method) envelope.Method { return envelope.Method{Handle: func(c any, r envelope.Request) error { return m.Handle(c, r) }} }",
      "func f(r envelope.Request) envelope.Request { return r }",
      "func f(r *envelope.Request) *envelope.Request { return r }",
      "func f(r []envelope.Request) []envelope.Request { return r }",
      "var (\n f func(r envelope.Request) error\n n int\n)",
    ])
      expect(asked(passes).status, passes).toBe(0);
    // A test calls the method as its peer does, and the server makes the request.
    const made = `package fixture\nimport "${prefix}pkg/envelope"\nvar r = envelope.Request{}\n`;
    for (const name of [`${from}/lookup_test.go`, "pkg/server/server.go"])
      expect(
        check({
          [name]: made,
          "pkg/envelope/envelope.go": "package envelope\n",
        }).status,
        name,
      ).toBe(0);
  });
  it("holds the command kit to its directions", () => {
    for (const from of [
      "apps/engine/boot",
      "apps/engine/modules/chat/inbound/cli/recovery",
    ])
      expect(edge(from, "pkg/pipe").status, from).toBe(0);
    for (const [from, to, code] of [
      [
        "apps/engine/modules/chat/infra/client",
        "pkg/pipe",
        "GO_LAYER_DIRECTION",
      ],
      [
        "apps/engine/modules/chat/inbound/rpc/turn",
        "pkg/pipe",
        "GO_RPC_DEPENDENCY",
      ],
      ["pkg/limit", "pkg/pipe", "GO_KIT_DEPENDENCY"],
      [
        "pkg/pipe",
        "apps/engine/modules/chat/inbound/peers/turn",
        "GO_KIT_DEPENDENCY",
      ],
      ["pkg/pipe", "gen/desktop/v1", "GO_KIT_DEPENDENCY"],
      ["pkg/pipe", "apps/engine/boot", "GO_KIT_DEPENDENCY"],
    ] as const)
      denied(edge(from, to), code, `${from}/policy.go`);
  });
  it("keeps the framed kits free of every application", () => {
    for (const kit of ["pkg/envelope", "pkg/server", "pkg/socket"]) {
      for (const to of [
        "pkg/limit",
        "pkg/ipc",
        "apps/engine/kernel/domain/failure",
        "gen/desktop/v1",
      ])
        expect(edge(kit, to).status, `${kit} -> ${to}`).toBe(0);
      for (const from of [
        "apps/engine/boot/container",
        "apps/engine/modules/chat/inbound/rpc/turn",
        "apps/engine/modules/computer/inbound/rpc/workspace",
      ])
        expect(edge(from, kit).status, `${from} -> ${kit}`).toBe(0);
      for (const to of [
        "apps/engine/modules/chat/inbound/peers/turn",
        "apps/engine/modules/chat/domain/turn",
        "apps/engine/modules/chat/inbound/rpc/turn",
        "apps/engine/modules/computer/inbound/rpc/workspace",
        "gen/computer/v1",
        "pkg/pipe",
        "apps/engine/kernel/infra/peers",
        "apps/engine/boot/container",
      ])
        denied(edge(kit, to), "GO_KIT_DEPENDENCY", `${kit}/policy.go`);
      for (const [from, code] of [
        ["apps/engine/modules/chat/app/services/turn", "GO_LAYER_DIRECTION"],
        ["apps/engine/modules/chat/infra/client", "GO_LAYER_DIRECTION"],
        [
          "apps/engine/modules/chat/inbound/cli/recovery",
          "GO_COMMAND_DEPENDENCY",
        ],
        ["pkg/limit", "GO_KIT_DEPENDENCY"],
      ] as const)
        denied(edge(from, kit), code, `${from}/policy.go`);
    }
    expect(edge("pkg/server", "pkg/envelope").status).toBe(0);
    expect(edge("pkg/socket", "pkg/server").status).toBe(0);
  });
  it("lets a framed kit name the envelope of the wire and nothing else of it", () => {
    const file = "pkg/server/server.go";
    const using = (body: string, alias = "wire ") =>
      check({
        [file]: `package server\nimport ${alias}"${prefix}gen/desktop/v1"\n${body}\n`,
        "gen/desktop/v1/wire.go": "package desktop\n",
      });
    const valid = using(
      "var _ wire.Request\nvar _ wire.Response\nvar _ = wire.Validate\nvar _ = wire.KnownMethod",
    );
    expect(valid.status, JSON.stringify(valid.report)).toBe(0);
    for (const refused of [
      using("var _ wire.ComputerConnectorHello"),
      using("var _ desktop.ChatArchiveListRequest", ""),
      using("var _ Request", ". "),
    ])
      denied(refused, "GO_KIT_DEPENDENCY", file);
  });
  it("refuses a module's name in a framed kit", () => {
    const file = "pkg/socket/socket.go";
    const naming = (text: string) =>
      check({ [file]: `package socket\nconst name = ${text}\n` });
    for (const text of ['"computer.workspace.list"', "`chat.browser.next`"])
      denied(naming(text), "GO_KIT_NAMES_MODULE", file);
    expect(naming('"desktop-call"').status).toBe(0);
    expect(
      check({
        "apps/engine/modules/chat/inbound/rpc/turn/turn.go":
          'package turn\nconst name = "chat.browser.next"\n',
      }).status,
    ).toBe(0);
  });
  it("holds no folder of transports, whatever file is in it", () => {
    for (const file of [
      "transport/desktop/server.go",
      "transport/desktop/notes.md",
      "transport/README.md",
    ])
      denied(
        check({
          [file]: "package desktop\n",
          [enforcementFile]: enforcement({
            migrated: migrate("GO_TRANSPORT_ROOT", "transport"),
          }),
        }),
        "GO_TRANSPORT_ROOT",
        file,
      );
    const inEngine = "apps/engine/transport/notes.md";
    denied(check({ [inEngine]: "notes\n" }), "GO_ENGINE_ROOT", inEngine);
  });
  it("admits the names of a generator only in generated contracts", () => {
    const made = "// Code generated by a plugin. DO NOT EDIT.\n" + source();
    const valid = check({
      "gen/computer/v1/workspace.pb.go": made,
      "gen/computer/v1/workspace.connect.go": made,
    });
    expect(valid.status, JSON.stringify(valid.report)).toBe(0);
    denied(
      check({ "gen/computer/v1/workspace.pb.go": source() }),
      "GO_SHORT_NAME",
    );
    denied(
      check({ "gen/desktop/v1/workspace.connect.go": made }),
      "GO_SHORT_NAME",
    );
    denied(check({ "gen/other/v1/workspace.pb.go": made }), "GO_UNCLASSIFIED");
  });

  it("lets the command kit use the standard library but no third-party module", () => {
    const valid = check({
      "pkg/pipe/serve.go":
        'package pipe\nimport ("flag"; "os")\nvar _ = flag.Bool\nvar _ = os.Args\n',
    });
    expect(valid.status, JSON.stringify(valid.report)).toBe(0);
    denied(
      check({ "pkg/pipe/serve.go": source("example.org/provider/sdk") }),
      "GO_KIT_DEPENDENCY",
      "pkg/pipe/serve.go",
    );
    denied(
      check({ "pkg/pipe/serve.go": source("C") }),
      "GO_KIT_DEPENDENCY",
      "pkg/pipe/serve.go",
    );
  });

  it("allows only deterministic SHA-256 value hashing in pure code", () => {
    const file = "apps/engine/modules/computer/domain/connector/policy.go";
    const valid = check({
      [file]:
        'package connector\nimport "crypto/sha256"\nvar _ = sha256.Sum256([]byte("x"))\n',
    });
    expect(valid.status, JSON.stringify(valid.report)).toBe(0);
    const invalid = check({
      [file]:
        'package connector\nimport "crypto/sha256"\nvar _ = sha256.New()\n',
    });
    denied(invalid, "GO_PURE_AMBIENT", file);
  });

  for (const dependency of [
    "os",
    "io",
    "io/fs",
    "net/http",
    "os/exec",
    "syscall",
    "math/rand/v2",
    "crypto/rand",
    "log",
    "runtime",
    "reflect",
    "example.org/sdk",
  ]) {
    for (const layer of ["domain", "app/services"] as const)
      it(`rejects ${dependency} in ${layer}`, () =>
        denied(
          check({
            [`apps/engine/modules/chat/${layer}/turn/policy.go`]:
              source(dependency),
          }),
          "GO_PURE_IMPORT",
        ));
  }

  for (const dependency of [
    "golang.org/x/text/cases",
    "golang.org/x/text/collate",
    "golang.org/x/text/language",
    "golang.org/x/text/unicode/norm",
  ]) {
    for (const layer of ["domain", "app/services"] as const)
      it(`accepts exact approved Unicode import ${dependency} in ${layer}`, () => {
        const result = check({
          [`apps/engine/modules/computer/${layer}/workspace/policy.go`]:
            source(dependency),
        });
        expect(result.status, JSON.stringify(result.report)).toBe(0);
      });
  }
  for (const dependency of [
    "golang.org/x/text",
    "golang.org/x/text/encoding",
    "golang.org/x/text/transform",
    "golang.org/x/text/message",
    "golang.org/x/text/unicode/bidi",
    "golang.org/x/text/unicode",
    "golang.org/x/text/internal/language",
    "golang.org/x/text/cases/extra",
    "golang.org/x/text/unicode/norm/extra",
    "golang.org/x/text/cases-extra",
    "golang.org/x/sys/unix",
  ]) {
    for (const layer of ["domain", "app/services"] as const)
      it(`rejects unapproved Unicode/native import ${dependency} in ${layer}`, () =>
        denied(
          check({
            [`apps/engine/modules/computer/${layer}/workspace/policy.go`]:
              source(dependency),
          }),
          "GO_PURE_IMPORT",
        ));
  }

  const escapeFixtures = [
    ["unsafe", source("unsafe"), "GO_PURE_ESCAPE"],
    [
      "cgo",
      'package turn\n/* void effect(void); */\nimport "C"\nfunc effect() { C.effect() }\n',
      "GO_PURE_ESCAPE",
    ],
    [
      "loader",
      'package turn\nimport p "plugin"\nvar loader = p.Open\n',
      "GO_DYNAMIC_LOADER",
    ],
    [
      "linkname",
      'package turn\nimport _ "unsafe"\n//go:linkname effect runtime.effect\nfunc effect()\n',
      "GO_LINKNAME",
    ],
    [
      "aliased-clock",
      'package turn\nimport clock "time"\nvar now = clock.Now\n',
      "GO_PURE_AMBIENT",
    ],
    [
      "dot-clock",
      'package turn\nimport . "time"\nvar now = Now\n',
      "GO_PURE_DOT_IMPORT",
    ],
    [
      "stdout",
      'package turn\nimport "fmt"\nvar output = fmt.Println\n',
      "GO_PURE_AMBIENT",
    ],
    [
      "builtin-output",
      'package turn\nfunc effect() { println("effect") }\n',
      "GO_PURE_AMBIENT",
    ],
    [
      "deadline",
      'package turn\nimport "context"\nvar timer = context.WithTimeout\n',
      "GO_PURE_AMBIENT",
    ],
    [
      "timezone",
      'package turn\nimport "time"\nvar zone = time.Local\n',
      "GO_PURE_AMBIENT",
    ],
    [
      "local-method",
      'package turn\nimport "time"\nfunc local(t time.Time) time.Time { return t.Local() }\n',
      "GO_PURE_AMBIENT",
    ],
    ["escaped-import", 'package turn\nimport _ "o\\x73"\n', "GO_PURE_IMPORT"],
    ["raw-import", "package turn\nimport _ `os`\n", "GO_PURE_IMPORT"],
  ] as const;
  for (const [name, fixture, code] of escapeFixtures)
    it(`rejects the ${name} escape`, () =>
      denied(
        check({
          "apps/engine/modules/chat/app/services/turn/policy.go": fixture,
        }),
        code,
      ));

  it("ignores fake imports and loader directives in strings/comments", () => {
    const result = check({
      "apps/engine/modules/chat/domain/turn/policy.go":
        'package turn\n// import "os"\n/* //go:linkname hidden */\nconst text = `import "plugin"\n//go:linkname hidden`\nconst quoted = "import \"os\""\n',
    });
    expect(result.status, JSON.stringify(result.report)).toBe(0);
  });
  it("does not interpret directives embedded in block comments", () => {
    const result = check({
      "apps/engine/modules/chat/domain/turn/policy.go":
        "package turn\n/*\n//go:linkname hidden runtime.hidden\n*/\n",
    });
    expect(result.status, JSON.stringify(result.report)).toBe(0);
  });
  it("rejects a real linkname directive even without an unsafe import", () =>
    denied(
      check({
        "apps/engine/modules/chat/domain/turn/policy.go":
          "package turn\n//go:linkname hidden runtime.hidden\nfunc hidden()\n",
      }),
      "GO_LINKNAME",
    ));
  it("accepts pure formatting, explicit UTC time values and app context ports", () => {
    const result = check({
      "apps/engine/modules/chat/app/ports/client/clock.go":
        'package client\nimport ("fmt"; clock "time"; "context")\ntype Clock interface { Read(context.Context) clock.Time }\nvar duration = clock.Second\nvar zone = clock.UTC\nvar format = fmt.Sprintf\n',
    });
    expect(result.status, JSON.stringify(result.report)).toBe(0);
  });
  it("accepts the declared generated schema validator imports", () => {
    const result = check({
      "gen/desktop/v1/wire.go": `// Code generated by Farol schema generator. DO NOT EDIT.
package v1
import ("encoding/json"; "errors"; "math"; "regexp"; "strconv"; "strings"; "time")
var decode = json.Unmarshal
var invalid = errors.New
var finite = math.IsInf
var pattern = regexp.MatchString
var number = strconv.ParseFloat
var trim = strings.TrimSpace
var timestamp = time.Parse
`,
      "tooling/desktop-validator.go.txt": 'package escape\nimport "os"\n',
    });
    expect(result.status, JSON.stringify(result.report)).toBe(0);
    expect(result.report.productionFiles).toBe(1);
  });
  it("does not extend the generated timestamp exception to domain", () =>
    denied(
      check({
        "apps/engine/modules/chat/domain/turn/policy.go":
          'package turn\nimport "time"\nvar timestamp = time.Parse\n',
      }),
      "GO_PURE_AMBIENT",
    ));
  it("still rejects ambient clocks in generated validators", () =>
    denied(
      check({
        "gen/desktop/v1/wire.go":
          'package v1\nimport "time"\nvar now = time.Now\n',
      }),
      "GO_PURE_AMBIENT",
    ));
  it("checks platform-tagged sources even on another host", () =>
    denied(
      check({
        "apps/engine/modules/chat/domain/turn/windows.go":
          "//go:build windows\n\n" + source("os"),
      }),
      "GO_PURE_IMPORT",
    ));
  it("finds package cycles with their complete path", () => {
    const result = check({
      "apps/engine/modules/chat/domain/turn/turn.go": source(
        prefix + "apps/engine/modules/chat/domain/slot",
      ),
      "apps/engine/modules/chat/domain/slot/slot.go": source(
        prefix + "apps/engine/modules/chat/domain/id",
      ),
      "apps/engine/modules/chat/domain/id/id.go": source(
        prefix + "apps/engine/modules/chat/domain/turn",
      ),
    });
    denied(result, "GO_CYCLE");
    expect(
      result.report.violations.find((item) => item.code === "GO_CYCLE")?.detail,
    ).toContain(
      "apps/engine/modules/chat/domain/id -> apps/engine/modules/chat/domain/turn -> apps/engine/modules/chat/domain/slot -> apps/engine/modules/chat/domain/id",
    );
  });
  it("rejects unresolved local package imports", () =>
    denied(
      check({
        "apps/engine/modules/chat/domain/turn/turn.go": source(
          prefix + "apps/engine/modules/chat/domain/missing",
        ),
      }),
      "GO_LOCAL_IMPORT",
    ));
  for (const location of [
    "unexpected/policy.go",
    "apps/engine/modules/agent/domain/task/task.go",
    "apps/engine/modules/chat/service/service.go",
    "apps/engine/modules/chat/app/service/turn/create.go",
    "apps/engine/modules/chat/app/ports/ports.go",
    "apps/engine/modules/chat/app/ports/turn/turn.go",
    "apps/engine/modules/chat/app/ports/repo/turn/turn.go",
    "pkg/misc/policy.go",
    "pkg/turnkit/policy.go",
    "pkg/chat/policy.go",
    "pkg/limit/extra/policy.go",
    // ADR-0007: every entry into a module lies below inbound, with its caller.
    "apps/engine/modules/chat/rpc/turn/server.go",
    "apps/engine/modules/chat/contracts/turn/contract.go",
    "apps/engine/modules/chat/command/recovery/command.go",
    "apps/engine/modules/chat/infra/peer/computer/client.go",
    "apps/engine/modules/task/desktop/delegation/ingress.go",
    // What the desktop calls is described, so it is an rpc.
    "apps/engine/modules/chat/inbound/desktop/turn/server.go",
    "apps/engine/modules/chat/inbound/turn/turn.go",
    "apps/engine/modules/chat/inbound/rpc/server.go",
  ])
    it(`fails closed for ${location}`, () =>
      denied(check({ [location]: source() }), "GO_UNCLASSIFIED", location));
  for (const filename of [
    "read_helpers.go",
    "farol-task.go",
    "Read.go",
    "_read.go",
    ".read.go",
    "20261002.go",
    "read_unix.go",
    "read_darwin_helpers.go",
    "read_amd64_darwin.go",
    "read_test_darwin.go",
    "read_test_test.go",
  ])
    it(`rejects the filename ${filename}`, () =>
      denied(
        check({
          [`apps/engine/modules/task/domain/task/${filename}`]: source(),
        }),
        "GO_SHORT_NAME",
      ));
  for (const filename of [
    "read_darwin.go",
    "read_linux_arm64.go",
    "read_arm64.go",
    "read_darwin_test.go",
    "read_windows_amd64_test.go",
  ])
    it(`accepts the Go toolchain suffix in ${filename}`, () => {
      const result = check({
        "apps/engine/modules/task/domain/task/read.go": source(),
        [`apps/engine/modules/task/domain/task/${filename}`]: source(),
      });
      expect(result.status, JSON.stringify(result.report)).toBe(0);
    });
  for (const location of [
    "apps/engine/kernel/domain/policy.go",
    "apps/engine/kernel/domain/digest/extra/policy.go",
    "apps/engine/kernel/app/pkg/policy.go",
    "apps/engine/kernel/app/clock/policy.go",
    "apps/engine/kernel/other/policy.go",
    "apps/engine/kernel/infra/peers/policy.go",
    "apps/engine/kernel/infra/clock/policy.go",
    "apps/engine/kernel/infra/peers/chat/policy.go",
  ])
    it(`rejects the kernel layout ${location}`, () =>
      denied(check({ [location]: source() }), "GO_KERNEL_LAYOUT", location));
  it("rejects generic helper names", () =>
    denied(
      check({ "apps/engine/modules/task/domain/task/utils.go": source() }),
      "GO_GENERIC_NAME",
    ));
  it("permits a documented generated naming exception only in gen", () => {
    const generated = "// Code generated by protoc. DO NOT EDIT.\npackage v1\n";
    expect(check({ "gen/desktop/v1/desktop.pb.go": generated }).status).toBe(0);
    denied(
      check({
        "apps/engine/modules/task/domain/task/desktop.pb.go": generated,
      }),
      "GO_SHORT_NAME",
    );
    denied(
      check({ "gen/desktop/v1/desktop.pb.go": source() }),
      "GO_SHORT_NAME",
    );
  });
  it("classifies native resources like any other Go", () =>
    denied(
      check({ "resources/native/go/archive.go": source() }),
      "GO_UNCLASSIFIED",
    ));
  it("rejects nested modules", () =>
    denied(
      check({
        "apps/engine/modules/chat/go.mod": "module escape\n",
        "apps/engine/modules/chat/domain/turn/turn.go": source(),
      }),
      "GO_NESTED_MODULE",
    ));
  it("does not silently exempt authored Go under desktop", () =>
    denied(check({ "apps/desktop/escape.go": source() }), "GO_UNCLASSIFIED"));
  it("excludes checker fixtures and build/dependency products", () => {
    expect(
      check({
        "tests/architecture/go-fixtures/invalid/escape.go": source(),
        "_output/build/escape.go": source(),
        "node_modules/sdk/escape.go": source(),
      }).status,
    ).toBe(0);
  });
  it("excludes historical root dist output including framework symlinks", () => {
    const result = check(
      {
        "apps/engine/modules/chat/domain/turn/policy.go": source(),
        "dist/package/go.mod": "module historical\n",
        "dist/package/Electron.framework/Versions/A/escape.go": source("os"),
      },
      true,
      { "dist/package/Electron.framework/Versions/Current": "A" },
    );
    expect(result.status, JSON.stringify(result.report)).toBe(0);
    expect(result.report.violations).toEqual([]);
    expect(result.report.productionFiles).toBe(1);
  });
  it("still checks authored Go in nested source directories named dist", () =>
    denied(
      check({ "apps/engine/modules/chat/domain/dist/policy.go": source("os") }),
      "GO_PURE_IMPORT",
      "apps/engine/modules/chat/domain/dist/policy.go",
    ));
  it.each([
    ["apps/engine/modules/chat/domain/turn/linked.go", "policy.go"],
    ["apps/engine/modules/chat/domain/dist", "turn"],
  ])("still rejects source symlinks at %s", (name, target) =>
    denied(
      check(
        { "apps/engine/modules/chat/domain/turn/policy.go": source() },
        true,
        {
          [name]: target,
        },
      ),
      "GO_SYMLINK",
      name,
    ),
  );
  it("does not classify test-only Go packages as production", () => {
    const result = check({
      "tests/protocol/server.go": source("net/http"),
      "tests/native/main.go": source("os"),
    });
    expect(result.status).toBe(0);
    expect(result.report.productionFiles).toBe(0);
  });
  it("requires a root module once root production Go exists", () =>
    denied(
      check({ "apps/engine/boot/main.go": source() }, false),
      "GO_MODULE_MISSING",
    ));
  it("rejects an unexpected root module identity", () =>
    denied(
      check({ "go.mod": "module githubXcom/legrch/farol\ngo 1.27.3\n" }),
      "GO_MODULE_IDENTITY",
    ));
  it("rejects toolchain drift", () =>
    denied(
      check({ "go.mod": "module github.com/legrch/farol\ngo 1.25.0\n" }),
      "GO_TOOLCHAIN",
    ));
  it("fails closed for malformed import declarations", () =>
    denied(
      check({
        "apps/engine/modules/chat/domain/turn/policy.go":
          'package turn\nimport ("errors"; os)\n',
      }),
      "GO_PARSE",
    ));
  it("does not mistake external prefix lookalikes for owned imports", () =>
    denied(
      check({
        "apps/engine/modules/chat/domain/turn/policy.go": source(
          "github.com/legrch/farol-extra/modules/chat/domain/turn",
        ),
      }),
      "GO_PURE_IMPORT",
    ));
  it.each([
    "inbound/peers/task",
    "app/services/task",
    "domain/task",
    "infra/peers/computer",
  ])("rejects an import of a module by a framed kit: %s", (layer) => {
    const result = check({
      "pkg/server/server.go": source(
        prefix + "apps/engine/modules/task/" + layer,
      ),
      ["apps/engine/modules/task/" + layer + "/target.go"]: source(),
    });
    // The target itself is admitted: only what the kit imports is refused.
    const refused = result.report.violations;
    expect(
      refused.filter(({ file }) => file !== "pkg/server/server.go"),
    ).toEqual([]);
    expect(refused.map(({ code }) => code)).toContain("GO_KIT_DEPENDENCY");
  });
});

// Checked-in synthetic snippets exercise lexical rules, not Go compilation,
// runtime behavior, semantic ownership, or native-host qualification.
const reportFixtures = JSON.parse(
  fs.readFileSync(
    path.join(root, "tests/fixtures/go-architecture/cases.json"),
    "utf8",
  ),
) as {
  name: string;
  files: Record<string, string>;
  reports: Finding[];
  blocking: string[];
  // The rules a fixture pins, when they are not those of ADR-0001.
  codes?: string[];
  notes?: Finding[];
}[];
const adr0001Codes = new Set([
  "GO_PACKAGE_NAME",
  "GO_CATCH_ALL_NAME",
  "GO_CAPABILITY_DIRECTION",
  "GO_INFRA_SERVICE",
  "GO_DTO_ALIAS",
]);
const plain = (findings: Scoped[]) =>
  findings.map(({ scope: _scope, ...finding }) => finding);

describe("ADR-0001 report-mode architecture guards", () => {
  it.each(reportFixtures)("reports $name", (fixture) => {
    const { files, reports, blocking, codes, notes = [] } = fixture;
    const pinned = codes ? new Set(codes) : adr0001Codes;
    const result = check(files);
    expect(result.status, JSON.stringify(result.report)).toBe(
      blocking.length ? 1 : 0,
    );
    expect(result.report.report.mode).toBe("report");
    // Other rules also report on these snippets; a fixture pins its own.
    const findings = plain(result.report.report.findings).filter(({ code }) =>
      pinned.has(code),
    );
    const noted = plain(result.report.notes).filter(({ code }) =>
      pinned.has(code),
    );
    expect(noted).toEqual(notes);
    expect(findings).toEqual(expect.arrayContaining(reports));
    expect(findings).toHaveLength(reports.length);
    expect(result.report.violations.map(({ code }) => code).sort()).toEqual(
      [...blocking].sort(),
    );
  });
});

const enforcementFile = "tooling/go-architecture-enforcement.json";
const enforcementSource = "bb8381d7682318524963506a3ae091a17d6560e0";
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
  "GO_PORT_SHAPE",
  "GO_PORT_IMPORT",
  "GO_CAPABILITY_IMPORT",
  "GO_APP_FORMAT",
  "GO_ERROR_TEXT",
  "GO_ERROR_INLINE",
  "GO_CONTRACT_SERVICE",
  "GO_PORT_VALUE",
  "GO_INBOUND_VALUE",
  "GO_TRANSPORT_ROOT",
  "GO_ROLE_FILE",
  "GO_KERNEL_COPY",
  "GO_CLIENT_FILE",
  "GO_SERVICE_FILE",
  "GO_USECASE_ORDER",
  "GO_SERVICE_EXTRA",
  "GO_INTERNAL_EXPORT",
  "GO_ONE_LINE",
  "GO_INFRA_SHAPE",
  "GO_IMPORT_NAME",
  "GO_IMPORT_HIDDEN",
];
// The migration switch only grows. When a module migrates a rule, add the
// scope to the enforcement file AND here in the same pull request; removing a
// migrated scope from the file fails this floor.
const migratedFloor: Record<string, string[]> = {
  GO_ONE_LINE: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_TRANSPORT_ROOT: ["transport"],
  GO_INFRA_SHAPE: ["chat", "computer", "release", "task"],
  GO_IMPORT_NAME: [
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
  ],
  GO_IMPORT_HIDDEN: [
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
  ],
  GO_KERNEL_COPY: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_ROLE_FILE: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_SERVICE_FILE: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_USECASE_ORDER: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_SERVICE_EXTRA: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  // Every rule blocks in every scope that has no recorded finding for it.
  GO_PACKAGE_NAME: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_PACKAGE_DIR: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_FILE_WORD: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_CATCH_ALL_NAME: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_CLIENT_FILE: [
    "boot",
    "chat",
    "cmd",
    "command",
    "gen",
    "pkg",
    "release",
    "transport",
  ],
  GO_TEST_ORPHAN: [
    "boot",
    "chat",
    "cmd",
    "command",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_TEST_MISSING: [
    "boot",
    "chat",
    "cmd",
    "command",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_BOOT_TEST: [
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_BOOT_FILE: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_BOOT_LOGIC: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_OPERATION_SHAPE: [
    "boot",
    "chat",
    "cmd",
    "command",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_CAPABILITY_DIRECTION: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_INFRA_SERVICE: [
    "boot",
    "chat",
    "cmd",
    "command",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_DTO_ALIAS: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_PORT_NAME: [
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
  ],
  GO_PORT_METHOD: [
    "boot",
    "chat",
    "cmd",
    "command",
    "gen",
    "pkg",
    "release",
    "task",
    "tests",
    "transport",
  ],
  GO_PORT_SHAPE: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_PORT_IMPORT: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_CAPABILITY_IMPORT: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_APP_FORMAT: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_ERROR_TEXT: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_ERROR_INLINE: [
    "boot",
    "chat",
    "cmd",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_CONTRACT_SERVICE: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_PORT_VALUE: [
    "boot",
    "chat",
    "cmd",
    "command",
    "computer",
    "gen",
    "pkg",
    "release",
    "task",
    "transport",
  ],
  GO_INBOUND_VALUE: [
    "boot",
    "cmd",
    "command",
    "gen",
    "pkg",
    "release",
    "transport",
  ],
};
type Row = Finding & { amount?: number };
type Enforcement = {
  version: number;
  source: string;
  migrated: Record<string, string[]>;
  exceptions: (Finding & { reason: string; removal: string })[];
  baseline: Row[];
};
const enforcement = (overrides: Partial<Enforcement> = {}) =>
  JSON.stringify({
    version: 3,
    source: enforcementSource,
    migrated: Object.fromEntries(migrationCodes.map((code) => [code, []])),
    exceptions: [],
    baseline: [],
    ...overrides,
  });
const migrate = (code: string, ...scopes: string[]) => ({
  ...Object.fromEntries(migrationCodes.map((item) => [item, [] as string[]])),
  [code]: scopes,
});

// Run the executable with extra arguments in a fresh root and return the
// enforcement file it leaves behind (the write option rewrites it).
function run(files: Record<string, string>, args: string[]) {
  const directory = fs.mkdtempSync(
    path.join(os.tmpdir(), "farol-go-architecture-"),
  );
  try {
    fs.writeFileSync(path.join(directory, "go.mod"), moduleFile);
    for (const [name, text] of Object.entries(files)) {
      fs.mkdirSync(path.dirname(path.join(directory, name)), {
        recursive: true,
      });
      fs.writeFileSync(path.join(directory, name), text);
    }
    const result = spawnSync(
      process.execPath,
      [checker, "--root", directory, ...args],
      { encoding: "utf8" },
    );
    const written = path.join(directory, enforcementFile);
    const text = fs.existsSync(written)
      ? fs.readFileSync(written, "utf8")
      : null;
    return {
      status: result.status,
      stdout: result.stdout,
      stderr: result.stderr,
      text,
      stored: text ? (JSON.parse(text) as Enforcement) : null,
    };
  } finally {
    fs.rmSync(directory, { recursive: true, force: true });
  }
}

describe("ADR-0002 enforcement switch", () => {
  const wordFile = "apps/engine/modules/chat/domain/turn/turnpolicy.go";
  const wordFinding = {
    code: "GO_FILE_WORD",
    file: wordFile,
    detail: "File name outside the admitted vocabulary: turnpolicy",
  };
  const taskFinding = {
    code: "GO_FILE_WORD",
    file: "apps/engine/modules/task/domain/task/taskpolicy.go",
    detail: "File name outside the admitted vocabulary: taskpolicy",
  };
  const files = {
    [wordFile]: "package turn\n",
    [taskFinding.file]: "package task\n",
  };

  it("keeps the real checkout green with a growing switch and exact rows", () => {
    const result = spawnSync(
      process.execPath,
      [checker, "--root", root, "--json"],
      { cwd: root, encoding: "utf8" },
    );
    expect(result.error).toBeUndefined();
    expect(result.status, result.stdout + result.stderr).toBe(0);
    const report = JSON.parse(result.stdout) as Report;
    const stored = JSON.parse(
      fs.readFileSync(path.join(root, enforcementFile), "utf8"),
    ) as Enforcement;
    expect(stored.version).toBe(3);
    expect(Object.keys(stored.migrated)).toEqual(migrationCodes);
    for (const [code, scopes] of Object.entries(migratedFloor))
      expect(stored.migrated[code]).toEqual(expect.arrayContaining(scopes));
    expect(report.report.migrated).toEqual(stored.migrated);
    expect(report.report.source).toBe(stored.source);
    expect(report.violations).toEqual([]);
    // Every report finding is exactly one baseline row and vice versa.
    expect(
      report.report.findings.map(({ scope: _scope, ...row }) => row),
    ).toEqual(stored.baseline);
  });

  it("reports every scope without an enforcement file", () => {
    const result = check(files);
    expect(result.status, JSON.stringify(result.report)).toBe(0);
    expect(result.report.report.source).toBeNull();
    expect(plain(result.report.report.findings)).toContainEqual(wordFinding);
    expect(result.report.report.counts.GO_FILE_WORD).toEqual({
      chat: 1,
      task: 1,
    });
  });

  it("prints report lines for one scope and the count table", () => {
    const result = run(files, ["--scope", "chat"]);
    expect(result.status, result.stderr).toBe(0);
    expect(result.stdout).toContain(
      `REPORT GO_FILE_WORD ${wordFile}: ${wordFinding.detail}`,
    );
    expect(result.stdout).not.toContain("taskpolicy");
    expect(result.stdout).toMatch(/^GO_FILE_WORD +0 +1 +0 .* 2$/mu);
  });

  it("blocks a rule only in its migrated scope", () => {
    const result = check({
      ...files,
      [enforcementFile]: enforcement({
        migrated: migrate("GO_FILE_WORD", "chat"),
        baseline: [taskFinding],
      }),
    });
    denied(result, "GO_FILE_WORD", wordFile);
    expect(
      result.report.violations.filter(({ code }) => code === "GO_FILE_WORD"),
    ).toEqual([wordFinding]);
    expect(
      result.report.report.findings.filter(
        ({ code }) => code === "GO_FILE_WORD",
      ),
    ).toEqual([{ ...taskFinding, scope: "task" }]);
  });

  it("admits a file that carries the name of its own exported function", () => {
    const own = "apps/engine/modules/chat/domain/turn/turnpolicy.go";
    const free = "apps/engine/modules/task/domain/task/taskpolicy.go";
    const result = check({
      [own]: "package turn\n\ntype T struct{}\n\nfunc (T) TurnPolicy() {}\n",
      [free]: "package task\n\nfunc TaskPolicy() {}\n",
    });
    expect(result.report.report.counts.GO_FILE_WORD ?? {}).toEqual({});
  });

  it.each([
    [
      "a function declared in another file",
      {
        [wordFile]: "package turn\n",
        "apps/engine/modules/chat/domain/turn/turn.go":
          "package turn\n\nfunc TurnPolicy() {}\n",
      },
    ],
    [
      "an unexported function",
      { [wordFile]: "package turn\n\nfunc turnpolicy() {}\n" },
    ],
  ])("refuses a file named after %s", (_, sources) => {
    const result = check(sources);
    expect(plain(result.report.report.findings)).toContainEqual(wordFinding);
  });

  it("refuses every stem the ADR refuses by name, whatever the file declares", () => {
    const stems =
      "value controller adapter shape group links native events errors darwin linux unix other".split(
        " ",
      );
    const files = stems.map(
      (stem) => `apps/engine/modules/chat/domain/turn/${stem}.go`,
    );
    const result = check(
      Object.fromEntries(
        stems.map((stem, index) => [
          files[index],
          `package turn\n\nfunc ${stem[0]!.toUpperCase()}${stem.slice(1)}() {}\n`,
        ]),
      ),
    );
    const refused = plain(result.report.report.findings) as {
      code: string;
      file: string;
    }[];
    expect(
      refused
        .filter(({ code }) => code === "GO_FILE_WORD")
        .map(({ file }) => file)
        .sort(),
    ).toEqual([...files].sort());
  });

  it("refuses a catch-all file name even when a function has it", () => {
    const file = "apps/engine/modules/chat/domain/turn/common.go";
    const result = check({ [file]: "package turn\n\nfunc Common() {}\n" });
    expect(plain(result.report.report.findings)).toContainEqual({
      code: "GO_CATCH_ALL_NAME",
      file,
      detail: "Catch-all production file name: common",
    });
  });

  it("excepts an exact reasoned row in a migrated scope", () => {
    const result = check({
      ...files,
      [enforcementFile]: enforcement({
        migrated: migrate("GO_FILE_WORD", "chat"),
        exceptions: [
          { ...wordFinding, reason: "Fixture", removal: "Rename the file" },
        ],
        baseline: [taskFinding],
      }),
    });
    expect(result.status, JSON.stringify(result.report)).toBe(0);
    expect(result.report.report.excepted).toEqual([
      {
        ...wordFinding,
        scope: "chat",
        reason: "Fixture",
        removal: "Rename the file",
      },
    ]);
  });

  it("rejects stale and unused exception rows", () => {
    const row = { reason: "Fixture", removal: "Rename the file" };
    const stale = check({
      [enforcementFile]: enforcement({
        migrated: migrate("GO_FILE_WORD", "chat"),
        exceptions: [{ ...wordFinding, ...row }],
      }),
    });
    denied(stale, "GO_EXCEPTION_STALE", enforcementFile);
    const unused = check({
      ...files,
      [enforcementFile]: enforcement({
        exceptions: [{ ...wordFinding, ...row }],
        baseline: [wordFinding, taskFinding],
      }),
    });
    denied(unused, "GO_EXCEPTION_STALE", enforcementFile);
  });

  it("fails a new finding even when a fix keeps the count equal", () => {
    // The ADR-0001 import guards keep exact rows: swapping one
    // infrastructure-to-service edge for another fails as new and stale.
    const service = "apps/engine/modules/chat/app/services/turn/service.go";
    const other = "apps/engine/modules/chat/app/services/slot/service.go";
    const client = "apps/engine/modules/chat/infra/client/client.go";
    const edge = (target: string) => ({
      code: "GO_INFRA_SERVICE",
      file: client,
      detail: prefix + target,
    });
    const result = check({
      [service]: "package turn\n",
      [other]: "package slot\n",
      [client]: `package client\nimport _ "${prefix}apps/engine/modules/chat/app/services/slot"\n`,
      [enforcementFile]: enforcement({
        baseline: [edge("apps/engine/modules/chat/app/services/turn")],
      }),
    });
    expect(result.report.report.counts.GO_INFRA_SERVICE).toEqual({ chat: 1 });
    // The bare service files also break other rules; this one pins the edges.
    expect(
      result.report.violations.filter(
        ({ code, detail }) =>
          ["GO_REPORT_NEW", "GO_BASELINE_STALE"].includes(code) &&
          detail.startsWith("GO_INFRA_SERVICE "),
      ),
    ).toEqual([
      {
        code: "GO_REPORT_NEW",
        file: client,
        detail: `GO_INFRA_SERVICE ${prefix}apps/engine/modules/chat/app/services/slot: not in the baseline; fix it (adding a row needs reviewed --write-baseline --admit-new)`,
      },
      {
        code: "GO_BASELINE_STALE",
        file: client,
        detail: `GO_INFRA_SERVICE ${prefix}apps/engine/modules/chat/app/services/turn: no matching report finding; delete the row (node tooling/check-go-architecture.mjs --write-baseline)`,
      },
    ]);
  });

  it("fails a baseline row in a migrated scope as stale", () => {
    const result = check({
      ...files,
      [enforcementFile]: enforcement({
        migrated: migrate("GO_FILE_WORD", "chat"),
        baseline: [wordFinding, taskFinding],
      }),
    });
    denied(result, "GO_BASELINE_STALE", wordFile);
  });

  const boot = (conditions: number) => ({
    "apps/engine/boot/app.go": `package boot\nfunc open(a bool) {\n${"\tif a {\n\t}\n".repeat(conditions)}}\n`,
  });
  const conditionRow = (amount: number) => ({
    code: "GO_BOOT_LOGIC",
    file: "apps/engine/boot/app.go",
    detail: "conditions other than err != nil",
    amount,
  });

  it("fails boot logic growth and a stale higher amount", () => {
    const at = (amount: number, conditions: number) =>
      check({
        ...boot(conditions),
        [enforcementFile]: enforcement({ baseline: [conditionRow(amount)] }),
      }).report.violations;
    expect(at(2, 2)).toEqual([]);
    expect(at(2, 3)).toEqual([
      {
        code: "GO_REPORT_NEW",
        file: "apps/engine/boot/app.go",
        detail:
          "GO_BOOT_LOGIC conditions other than err != nil: amount 3 exceeds the baseline 2; remove the new occurrences",
      },
    ]);
    expect(at(2, 1)).toEqual([
      {
        code: "GO_BASELINE_STALE",
        file: "apps/engine/boot/app.go",
        detail:
          "GO_BOOT_LOGIC conditions other than err != nil: amount 1 is below the baseline 2; set it to 1 (node tooling/check-go-architecture.mjs --write-baseline)",
      },
    ]);
  });

  it("writes the baseline only downward unless new rows are admitted", () => {
    const tree = {
      ...boot(1),
      [wordFile]: "package turn\n",
      [enforcementFile]: enforcement({
        baseline: [
          conditionRow(4),
          taskFinding,
          {
            ...wordFinding,
            file: "apps/engine/modules/chat/domain/turn/gone.go",
          },
        ],
      }),
    };
    const shrink = run(tree, ["--write-baseline"]);
    // The new chat finding is still refused; stale rows and amounts are gone.
    expect(shrink.status).toBe(1);
    expect(shrink.stdout).toContain(`GO_REPORT_NEW ${wordFile}`);
    expect(shrink.stdout).not.toContain("GO_BASELINE_STALE");
    expect(shrink.stored?.baseline).toEqual([conditionRow(1)]);
    const admit = run(tree, ["--write-baseline", "--admit-new"]);
    expect(admit.status, admit.stdout).toBe(0);
    expect(admit.stored?.baseline).toEqual([conditionRow(1), wordFinding]);
    expect(run(tree, ["--admit-new"]).stderr).toContain(
      "--admit-new requires --write-baseline",
    );
    expect(run(files, ["--write-baseline"]).stderr).toContain(
      `--write-baseline requires ${enforcementFile}`,
    );
  });

  it("writes the enforcement file in the repository's Prettier form", async () => {
    const result = run(
      {
        ...files,
        [enforcementFile]: enforcement({
          migrated: migrate("GO_FILE_WORD", "chat", "task"),
          exceptions: [
            { ...wordFinding, reason: "Fixture", removal: "Rename the file" },
            { ...taskFinding, reason: "Fixture", removal: "Rename the file" },
          ],
          baseline: [
            { ...wordFinding, file: "apps/engine/modules/chat/gone.go" },
          ],
        }),
      },
      ["--write-baseline"],
    );
    expect(result.status, result.stdout + result.stderr).toBe(0);
    expect(result.stored?.migrated.GO_FILE_WORD).toEqual(["chat", "task"]);
    expect(result.stored?.baseline).toEqual([]);
    const text = result.text ?? "";
    const options =
      (await prettier.resolveConfig(path.join(root, enforcementFile))) ?? {};
    expect(
      await prettier.format(text, { ...options, filepath: enforcementFile }),
    ).toBe(text);
  });

  it("cannot migrate away an existing blocking rule", () => {
    const file = "apps/engine/modules/chat/app/services/turn/read.go";
    const result = check({
      [file]: 'package turn\nimport _ "os"\n',
      [enforcementFile]: enforcement(),
    });
    denied(result, "GO_PURE_IMPORT", file);
  });

  const row = { code: "GO_FILE_WORD", file: "a.go", detail: "x" };
  it.each([
    ["envelope", null],
    ["version", JSON.parse(enforcement({ version: 2 }))],
    ["source", JSON.parse(enforcement({ source: "main" }))],
    ["extra key", { ...JSON.parse(enforcement()), ceilings: {} }],
    [
      "unknown scope",
      JSON.parse(enforcement({ migrated: migrate("GO_FILE_WORD", "apps") })),
    ],
    [
      "unsorted scopes",
      JSON.parse(
        enforcement({ migrated: migrate("GO_FILE_WORD", "task", "chat") }),
      ),
    ],
    [
      "missing rule",
      JSON.parse(enforcement({ migrated: { GO_FILE_WORD: [] } })),
    ],
    [
      "blocking rule",
      JSON.parse(enforcement({ migrated: migrate("GO_PURE_IMPORT", "chat") })),
    ],
    [
      "blocking baseline row",
      JSON.parse(
        enforcement({ baseline: [{ ...row, code: "GO_PURE_IMPORT" }] }),
      ),
    ],
    [
      "wildcard baseline row",
      JSON.parse(
        enforcement({ baseline: [{ ...row, file: "apps/engine/modules/**" }] }),
      ),
    ],
    [
      "zero amount",
      JSON.parse(enforcement({ baseline: [{ ...row, amount: 0 }] })),
    ],
    [
      "duplicate baseline row",
      JSON.parse(enforcement({ baseline: [row, row] })),
    ],
    [
      "blocking exception",
      JSON.parse(
        enforcement({
          exceptions: [
            { ...row, code: "GO_PURE_IMPORT", reason: "r", removal: "r" },
          ],
        }),
      ),
    ],
    [
      "reasonless exception",
      JSON.parse(
        enforcement({ exceptions: [{ ...row, reason: " ", removal: "r" }] }),
      ),
    ],
    [
      "duplicate exception",
      JSON.parse(
        enforcement({
          exceptions: [
            { ...row, reason: "r", removal: "r" },
            { ...row, reason: "r", removal: "r" },
          ],
        }),
      ),
    ],
  ])("rejects an invalid enforcement file: %s", (_name, envelope) => {
    const result = run({ [enforcementFile]: JSON.stringify(envelope) }, [
      "--json",
    ]);
    expect(result.status).toBe(1);
    expect(result.stderr).toContain("Invalid Go architecture enforcement");
  });
});

// Each ADR-0002 migration rule: a violation fixture reports exactly the
// expected finding and a conforming fixture reports none of that code. These
// are lexical source fixtures, not compilation or runtime evidence.
function reportsOf(files: Record<string, string>, code: string) {
  const result = check(files);
  expect(result.status, JSON.stringify(result.report)).toBe(0);
  return plain(result.report.report.findings).filter(
    (finding) => finding.code === code,
  );
}
const turn = "apps/engine/modules/chat/domain/turn";
const service = "apps/engine/modules/chat/app/services/turn";
const behavior = 'package turn\nfunc Valid(s string) bool { return s != "" }\n';

describe("ADR-0002 migration rules", () => {
  it("GO_CLIENT_FILE refuses a bundle and a method under another name", () => {
    const clients = "apps/engine/modules/chat/infra/clients/clock";
    const peers = "apps/engine/modules/task/infra/peers/settings";
    const files = {
      [`${clients}/client.go`]: `package clock
type Client struct{}
func New() *Client { return &Client{} }
func (*Client) Now() {}
func (Client) After() {}
`,
      [`${peers}/answer.go`]:
        "package settings\nfunc (r Settings) Clear() {}\n",
    };
    denied(
      check({
        ...files,
        [enforcementFile]: enforcement({
          migrated: migrate("GO_CLIENT_FILE", "chat"),
        }),
      }),
      "GO_CLIENT_FILE",
      `${clients}/client.go`,
    );
    expect(reportsOf(files, "GO_CLIENT_FILE").map(({ file }) => file)).toEqual(
      Object.keys(files),
    );
  });

  it("GO_CLIENT_FILE knows a protocol by its types, not by its names", () => {
    const file = "apps/engine/modules/chat/infra/clients/store/client.go";
    const found = (methods: string) =>
      reportsOf(
        { [file]: `package store\ntype Client struct{}\n${methods}` },
        "GO_CLIENT_FILE",
      ).length;
    expect(
      found(`func (Client) Seek(ctx context.Context, q Query) error { return nil }
func (Client) ReadAt(ctx context.Context, q Query) error { return nil }
`),
    ).toBe(1);
    expect(
      found(`func (Client) Seek(offset int64, whence int) (int64, error) { return 0, nil }
func (Client) ReadAt(p []byte, off int64) (n int, err error) { return 0, nil }
func (Client) Write(p []byte) (int, error) { return 0, nil }
func (Client) MarshalJSON() ([]byte, error) { return nil, nil }
func (Client) Close() error { return nil }
`),
    ).toBe(0);
  });

  it("GO_CLIENT_FILE admits the named operation, the constructor file and private handles", () => {
    const peers = "apps/engine/modules/chat/infra/peers/route";
    expect(
      reportsOf(
        {
          [`${peers}/client.go`]: `package route
type Client struct{}
func New() (*Client,error) { return &Client{},nil }
func (*Client) Current() {}
func (Client) String() string { return "" }
func (Client) Close() error { return nil }
func (Client) MarshalJSON() ([]byte,error) { return nil,nil }
func (Client) UnmarshalJSON([]byte) error { return nil }
func (Client) Read(raw []byte) (int,error) { return 0,nil }
func (s *session) Start() {}
func (s *session) End() {}
`,
          [`${peers}/read.go`]:
            "package route\nfunc (p *Client) Read(ctx Context, q Request) {}\n",
          [`${peers}/unsupported.go`]:
            "//go:build !darwin && !linux\n\npackage route\nfunc (Client) Start() {}\nfunc (Client) End() {}\n",
        },
        "GO_CLIENT_FILE",
      ),
    ).toEqual([]);
  });

  it("GO_KERNEL_USERS asks two owners of a kernel package", () => {
    const shared = "apps/engine/kernel/domain/opaque";
    const imports = `package turn\nimport _ "${prefix}${shared}"\n`;
    const users = (files: Record<string, string>) =>
      check({
        "apps/engine/cmd/farol/main.go": "package main\n",
        [`${shared}/id.go`]: "package id\n",
        [`${turn}/turn.go`]: imports,
        ...files,
      }).report.violations.filter(({ code }) => code === "GO_KERNEL_USERS");
    // One module, twice and from a test of another, is one owner.
    expect(
      users({
        [`${service}/turn.go`]: imports,
        "apps/engine/modules/task/domain/turn/turn_test.go": imports,
      }),
    ).toEqual([
      {
        code: "GO_KERNEL_USERS",
        file: shared,
        detail:
          "Fewer than two owners import this kernel package: move it into its one user",
      },
    ]);
    expect(
      users({ "apps/engine/modules/task/domain/turn/turn.go": imports }),
    ).toEqual([]);
    // A file that nothing builds is no user.
    expect(
      users({
        "apps/engine/modules/task/domain/turn/turn.go": `//go:build ignore\n\n${imports}`,
      }),
    ).toHaveLength(1);
    // Another kernel package is an owner, and needs its own two.
    const fence = "apps/engine/kernel/domain/fence";
    expect(
      users({ [`${fence}/fence.go`]: imports.replace("turn", "fence") }).map(
        ({ file }) => file,
      ),
    ).toEqual([fence]);
  });

  it("GO_KERNEL_COPY refuses an expression that the kernel replaces", () => {
    const literal = (hex: string) => ({
      digest: `^[${hex}]{64}$`,
      uuid: `^[${hex}]{8}-[${hex}]{4}-4[${hex}]{3}-[89ab][${hex}]{3}-[${hex}]{12}$`,
    });
    const declare = (value: string) =>
      `package turn\nvar shape = \`${value}\`\n`;
    for (const hex of ["a-f0-9", "0-9a-f"])
      for (const [name, owner] of [
        ["digest", "digest.Valid"],
        ["uuid", "uuid.V4"],
      ] as const)
        expect(
          reportsOf(
            { [`${turn}/turn.go`]: declare(literal(hex)[name]) },
            "GO_KERNEL_COPY",
          ),
        ).toEqual([
          expect.objectContaining({
            file: `${turn}/turn.go`,
            detail: `Copy of a kernel rule: use ${owner} of apps/engine/kernel/domain`,
          }),
        ]);
    // The owner, a test and an expression with another grammar are no copy.
    const exact = literal("a-f0-9").digest;
    expect(
      reportsOf(
        {
          "apps/engine/kernel/domain/digest/digest.go": declare(exact).replace(
            "turn",
            "digest",
          ),
          [`${turn}/turn.go`]: declare(`${exact.slice(0, -1)}\\.json$`),
          [`${turn}/turn_test.go`]: declare(exact),
        },
        "GO_KERNEL_COPY",
      ),
    ).toEqual([]);
    const blocked = run(
      {
        [`${turn}/turn.go`]: declare(exact),
        [enforcementFile]: enforcement({
          migrated: migrate("GO_KERNEL_COPY", "chat"),
        }),
      },
      [],
    );
    expect(blocked.status, blocked.stdout).toBe(1);
    expect(blocked.stdout).toContain(`GO_KERNEL_COPY ${turn}/turn.go: `);
  });

  it("GO_KERNEL_COPY refuses an identity and a digest made by hand", () => {
    const source = (imports: string, body: string) =>
      `package turn\nimport (\n${imports}\n)\nfunc made(data []byte) string {\n${body}\n}\n`;
    const details = (file: string, text: string) =>
      reportsOf({ [file]: text }, "GO_KERNEL_COPY").map(({ detail }) => detail);
    // Outside the pure layers, which may import no source of random bytes.
    const file = "apps/engine/modules/chat/infra/turn/turn.go";
    const uuid = (random: string, mask: string) =>
      source(
        random,
        `var id [16]byte\nrand.Read(id[:])\nid[6] = id[6]&0x0F | ${mask}\nreturn string(id[:])`,
      );
    for (const mask of ["0x40", "0X40"])
      expect(details(file, uuid('"crypto/rand"', mask))).toEqual([
        "Copy of a kernel rule: made makes a UUID by hand, use id.Random of pkg/id",
      ]);
    // Another source of numbers, another mask and random bytes alone are none.
    expect(details(file, uuid('"math/rand/v2"', "0x40"))).toEqual([]);
    expect(details(file, uuid('"crypto/rand"', "0x400"))).toEqual([]);
    // The mask on another value than byte 6 of the random bytes is a flag.
    for (const flag of ["flags |= 0x40", "other[6] |= 0x40", "id[5] |= 0x40"])
      expect(
        details(
          file,
          source(
            '"crypto/rand"',
            `var id, other [16]byte\nvar flags byte\nrand.Read(id[:])\n${flag}\nreturn string(id[:])`,
          ),
        ),
      ).toEqual([]);

    const imports = '"crypto/sha256"\n"encoding/hex"';
    const spelled = source(
      imports,
      "sum := sha256.Sum256(data)\nreturn hex.EncodeToString(sum[:])",
    );
    const refused =
      "Copy of a kernel rule: made spells the digest sum by hand, use digest.Of of apps/engine/kernel/domain/digest";
    expect(details(file, spelled)).toEqual([refused]);
    // Also as the value of a member, and in a kernel package but the owner.
    expect(
      details(
        file,
        source(
          imports,
          "sum := sha256.Sum256(data)\nreturn Seal{sum: hex.EncodeToString(sum[:])}.sum",
        ),
      ),
    ).toEqual([refused]);
    expect(
      details("apps/engine/kernel/domain/fence/fence.go", spelled),
    ).toEqual([refused]);
    // The raw bytes used too, a part of them and the hash of a stream stay.
    for (const body of [
      "sum := sha256.Sum256(data)\nkeep(sum)\nreturn hex.EncodeToString(sum[:])",
      "sum := sha256.Sum256(data)\nreturn hex.EncodeToString(sum[:12])",
      "sum := sha256.New()\nsum.Write(data)\nreturn hex.EncodeToString(sum.Sum(nil))",
      // A key of a map is the digest itself, also where a type is left out.
      "sum := sha256.Sum256(data)\nreturn map[[32]byte]string{sum: hex.EncodeToString(sum[:])}[sum]",
      "sum := sha256.Sum256(data)\nkeep(map[[32]byte]string{sum: hex.EncodeToString(sum[:])})",
      "sum := sha256.Sum256(data)\nkeep(map[[32]byte]pkg.Row{sum: {Sum: hex.EncodeToString(sum[:])}})",
    ])
      expect(details(file, source(imports, body))).toEqual([]);
    // Two variables of one name are two digests: a raw one hides no other.
    const raw = "sum := sha256.Sum256(data)\nkeep(sum)";
    const text = "sum := sha256.Sum256(data)\nkeep(hex.EncodeToString(sum[:]))";
    for (const body of [
      `if len(data) > 1 {\n${raw}\n} else {\n${text}\n}`,
      `if len(data) > 1 {\n${text}\n} else {\n${raw}\n}`,
      `${raw}\nfunc() {\n${text}\n}()`,
      `${text}\n{\n${raw}\n}`,
    ])
      expect(details(file, source(imports, `${body}\nreturn ""`))).toEqual([
        refused,
      ]);
    // The owners, a test, a generated file and a pinned one are not judged.
    const both = source(
      `"crypto/rand"\n${imports}`,
      "rand.Read(data)\ndata[6] |= 0x40\nsum := sha256.Sum256(data)\nreturn hex.EncodeToString(sum[:])",
    );
    expect(details(file, both)).toHaveLength(2);
    expect(details("pkg/id/id.go", both)).toEqual([
      expect.stringContaining("digest.Of"),
    ]);
    expect(details("apps/engine/kernel/domain/digest/of.go", spelled)).toEqual(
      [],
    );
    expect(details(file.replace(".go", "_test.go"), both)).toEqual([]);
    expect(
      details(file, `// Code generated by tool. DO NOT EDIT.\n${both}`),
    ).toEqual([]);
    const pinned = "apps/engine/modules/computer/infra/process/host.go";
    expect(
      reportsOf(
        {
          [pinned]: both,
          "tooling/shell-platform.json": JSON.stringify({
            compilerInputs: [{ path: pinned }],
          }),
        },
        "GO_KERNEL_COPY",
      ),
    ).toEqual([]);
  });

  it("GO_PACKAGE_NAME admits the ADR-0002 words", () => {
    for (const word of ["budget", "peer", "settings", "failure", "selftest"])
      expect(
        reportsOf(
          {
            [`apps/engine/modules/chat/domain/${word}/policy.go`]: `package ${word}\n`,
          },
          "GO_PACKAGE_NAME",
        ),
      ).toEqual([]);
  });

  // G2b (owner-approved 2026-11-27): the directory words and the three
  // decisions are admitted; the rejected words stay findings.
  it("GO_PACKAGE_NAME admits the G2b directory words and rejects the plurals", () => {
    for (const word of [
      "integration",
      "startup",
      "launcher",
      "updater",
      "error",
      "detail",
      "selftest",
      "json",
      "codec",
    ])
      expect(
        reportsOf(
          {
            [`apps/engine/modules/chat/domain/${word}/policy.go`]: `package ${word}\n`,
          },
          "GO_PACKAGE_NAME",
        ),
      ).toEqual([]);
    for (const word of ["errors", "details", "events", "native", "value"])
      expect(
        reportsOf(
          {
            [`apps/engine/modules/chat/domain/${word}/policy.go`]: `package ${word}\n`,
          },
          "GO_PACKAGE_NAME",
        ),
      ).toEqual([
        {
          code: "GO_PACKAGE_NAME",
          file: `apps/engine/modules/chat/domain/${word}`,
          detail: `Package name outside the admitted vocabulary: ${word}`,
        },
      ]);
  });

  it("GO_PACKAGE_DIR requires the clause to equal the directory", () => {
    expect(
      reportsOf({ [`${turn}/policy.go`]: "package turn\n" }, "GO_PACKAGE_DIR"),
    ).toEqual([]);
    expect(
      reportsOf(
        { "apps/engine/cmd/farol/main.go": "package main\n" },
        "GO_PACKAGE_DIR",
      ),
    ).toEqual([]);
    expect(
      reportsOf({ [`${turn}/policy.go`]: "package state\n" }, "GO_PACKAGE_DIR"),
    ).toEqual([
      {
        code: "GO_PACKAGE_DIR",
        file: turn,
        detail: "Package clause state must equal turn",
      },
    ]);
    expect(
      reportsOf(
        { "apps/engine/cmd/farol/main.go": "package farol\n" },
        "GO_PACKAGE_DIR",
      ),
    ).toEqual([
      {
        code: "GO_PACKAGE_DIR",
        file: "apps/engine/cmd/farol",
        detail: "Package clause farol must equal main",
      },
    ]);
  });

  it("GO_FILE_WORD checks the stem against the shared vocabulary", () => {
    expect(
      reportsOf(
        {
          [`${turn}/policy.go`]: "package turn\n",
          [`${turn}/policy_darwin.go`]: "package turn\n",
          [`${turn}/turn_linux_arm64.go`]: "package turn\n",
          [`${turn}/common.go`]: "package turn\n",
        },
        "GO_FILE_WORD",
      ),
    ).toEqual([]);
    expect(
      reportsOf(
        {
          [`${turn}/turnpolicy.go`]: "package turn\n",
          [`${turn}/policydarwin_darwin.go`]: "package turn\n",
        },
        "GO_FILE_WORD",
      ),
    ).toEqual([
      {
        code: "GO_FILE_WORD",
        file: `${turn}/policydarwin_darwin.go`,
        detail: "File name outside the admitted vocabulary: policydarwin",
      },
      {
        code: "GO_FILE_WORD",
        file: `${turn}/turnpolicy.go`,
        detail: "File name outside the admitted vocabulary: turnpolicy",
      },
    ]);
  });

  it("GO_FILE_WORD admits the G2b stems and still rejects the catch-all and plural words", () => {
    const stem = (word: string) => `${turn}/${word}.go`;
    const admitted = [
      "owner",
      "search",
      "observe",
      "create",
      "continue",
      "message",
      "json",
      "codec",
      "selftest",
      "integration",
      "startup",
      "launcher",
      "updater",
      "error",
      "detail",
      "wire",
    ];
    expect(
      reportsOf(
        Object.fromEntries(
          admitted.map((word) => [stem(word), "package turn\n"]),
        ),
        "GO_FILE_WORD",
      ),
    ).toEqual([]);
    const rejected = [
      "adapter",
      "controller",
      "errors",
      "events",
      "group",
      "links",
      "linux",
      "native",
      "other",
      "results",
      "shape",
      "unix",
      "value",
    ];
    expect(
      reportsOf(
        Object.fromEntries(
          rejected.map((word) => [stem(word), "package turn\n"]),
        ),
        "GO_FILE_WORD",
      ),
    ).toEqual(
      rejected.map((word) => ({
        code: "GO_FILE_WORD",
        file: stem(word),
        detail: `File name outside the admitted vocabulary: ${word}`,
      })),
    );
  });

  it("keeps helper and record refused although the approved list names them", () => {
    expect(
      reportsOf(
        { [`${turn}/helper.go`]: "package turn\n" },
        "GO_CATCH_ALL_NAME",
      ),
    ).toEqual([
      {
        code: "GO_CATCH_ALL_NAME",
        file: `${turn}/helper.go`,
        detail: "Catch-all production file name: helper",
      },
    ]);
    denied(
      check({ [`${turn}/record.go`]: "package turn\n" }),
      "GO_GENERIC_NAME",
      `${turn}/record.go`,
    );
  });

  it("GO_FUNCTION_DEPENDENCY admits only the clock in application dependencies", () => {
    const file = `${service}/service.go`;
    const code = "GO_FUNCTION_DEPENDENCY";
    for (const declaration of [
      "type Deps struct { Wait func() error }",
      "type DeliveryDeps struct { Now, Later func() time.Time }",
      "type Deps[T any] struct { Load func() T }",
      "type Deps struct { Now func() int }",
      "type Deps struct { wait func() error }",
      "type Deps struct { Waits []func() error }",
      "type Deps struct { Waits map[string]*func() error }",
      // A name does not hide what the type is.
      "type Step func() error\ntype Deps struct { Close Step }",
      "type Step = func() error\ntype Next Step\ntype Deps struct { Close Next }",
      "type Step func() error\ntype Deps struct { Step }",
      // Composition fills the open fields of every owner, not only its Deps.
      "type Session[A any] struct { Owner func(A) error }",
      "type Steps struct { Close, Retire func() error }",
      // A constructor takes what its owner keeps.
      "func New(open func() error) *Service { return nil }",
      "func NewHolder(name string, unknown func() bool) *Service { return nil }",
      "func New(now func() time.Time, open ...func() error) *Service { return nil }",
      "func Over(open func() error) *Service { return nil }",
      "type OpenParams struct { NewID func() string }\nfunc Open(params OpenParams) *Service { return nil }",
      "type Step func() error\nfunc New(close Step) *Service { return nil }",
    ])
      denied(check({ [file]: `package turn\n${declaration}\n` }), code, file);
    const callback = "package turn\ntype Deps struct { Read func() }\n";
    for (const declaration of [
      "type Deps struct { Now func() time.Time }",
      "type Clock func() time.Time\ntype Deps struct { Now Clock }",
      "func New(opener Opener, now func() time.Time) *Service { return nil }",
      // One call runs its argument under the lock that it holds.
      "type HoldParams struct { Inspect func() error }",
      "func (s *Service) Hold(inspect func() error) error { return nil }",
      "func (s *Service) Hold(params HoldParams) error { return nil }\ntype HoldParams struct { Inspect func() error }",
      "func For(s *Service, run func() error) Serving { return Serving{} }",
      "func inOrder(steps ...func() error) error { return nil }",
      // What a package fills itself is no dependency.
      "type Turn struct { current func() bool }",
      "type turn struct { Current func() bool }",
    ])
      expect(
        check({
          [file]: `package turn\n${declaration}\n`,
          [`${service}/service_test.go`]: `${callback}func TestDeps(t *testing.T) {}\n`,
          [`${turn}/turn.go`]: callback,
        }).report.violations.filter((item) => item.code === code),
        declaration,
      ).toEqual([]);
  });

  it("GO_FUNCTION_DEPENDENCY follows a function type through a port package", () => {
    const file = `${service}/service.go`;
    const port = `${service.split("/app/")[0]}/app/ports/peer/conversation.go`;
    const using = (type: string) => ({
      [port]:
        "package peer\ntype Ready func() bool\ntype Setup interface { Ready() bool }\n",
      [file]: `package turn\nimport peerport "github.com/legrch/farol/${port.slice(0, port.lastIndexOf("/"))}"\ntype Deps struct { Ready peerport.${type} }\n`,
    });
    denied(check(using("Ready")), "GO_FUNCTION_DEPENDENCY", file);
    expect(
      check(using("Setup")).report.violations.filter(
        ({ code }) => code === "GO_FUNCTION_DEPENDENCY",
      ),
    ).toEqual([]);
  });

  it("GO_GENERIC_NAME names what a constructor needs Deps", () => {
    const file = `${turn}/turn.go`;
    denied(
      check({ [file]: "package turn\n\ntype Dependencies struct{}\n" }),
      "GO_GENERIC_NAME",
      file,
    );
    for (const other of [
      "type Dependencies[A any, B ~[]int] struct{}",
      "type (\n\tPart struct{}\n\tpartDependencies struct{}\n)",
    ])
      denied(
        check({ [file]: `package turn\n\n${other}\n` }),
        "GO_GENERIC_NAME",
        file,
      );
    for (const admitted of [
      "type Deps struct{}",
      "type Deps[A any] struct{}",
      "type Deps struct {\n\tDependencies struct{}\n}",
      "const text = `\ntype Dependencies struct{}\n`",
    ])
      expect(check({ [file]: `package turn\n\n${admitted}\n` }).status).toBe(0);
  });

  it.each([
    ["infra/repos", "Repo", "Repository"],
    ["infra/clients", "Client", "Adapter"],
    ["infra/peers", "Client", "Peer"],
    ["inbound/peers", "Server", "Contract"],
  ])("GO_GENERIC_NAME names what New makes in %s %s", (layer, name, other) => {
    const file = `apps/engine/modules/chat/${layer}/turn/${name.toLowerCase()}.go`;
    const made = (type: string) =>
      `package turn\n\ntype ${type} struct{}\n\nfunc New() (*${type}, error) { return nil, nil }\n`;
    denied(check({ [file]: made(other) }), "GO_GENERIC_NAME", file);
    expect(check({ [file]: made(name) }).status).toBe(0);
    const signed = (signature: string) =>
      check({
        [file]: `package turn\n\ntype ${other} struct{}\n\nfunc New${signature} {\n\treturn\n}\n`,
      }).report.violations.filter(
        (violation: { code: string }) => violation.code === "GO_GENERIC_NAME",
      ).length;
    for (const refused of [
      `() (out *${other}, err error)`,
      `(\n\tone string,\n\ttwo string,\n) *${other}`,
      `[A any](a A) (*${other}, error)`,
      `() (\n\t*${other},\n\terror,\n)`,
    ])
      expect(signed(refused), refused).toBe(1);
    for (const admitted of [
      `() (out *${name}, err error)`,
      `() (client.${other}, error)`,
      `() (error, *${other})`,
      `(a ${other}) *${name}`,
      `() func() *${other}`,
    ])
      expect(signed(admitted), admitted).toBe(0);
  });

  it.each([
    ["infra/repos", "Repo", "repo"],
    ["infra/clients", "Client", "client"],
    ["infra/peers", "Client", "client"],
    ["inbound/peers", "Server", "server"],
  ])("GO_ROLE_FILE keeps the main type of %s in its file", (at, type, stem) => {
    const file = (name: string) =>
      `apps/engine/modules/chat/${at}/turn/${name}.go`;
    const found = (name: string, declared = `type ${type} struct{}`) =>
      check({
        [file(name)]: `package turn\n\n${declared}\n`,
      }).report.violations.filter(
        (violation: { code: string }) => violation.code === "GO_ROLE_FILE",
      );
    expect(found("turn")).toMatchObject([
      { file: file("turn"), detail: `${type} stands in ${stem}.go` },
    ]);
    expect(found("turn", `type ${type}[A any] struct{}`)).toHaveLength(1);
    for (const admitted of [stem, `${stem}_darwin`])
      expect(found(admitted), admitted).toEqual([]);
    // The fallback of the other systems is the only other place.
    const fallback = (name: string, line: string) =>
      check({
        [file(name)]: `${line}package turn\n\ntype ${type} struct{}\n`,
      }).report.violations.filter(
        (violation: { code: string }) => violation.code === "GO_ROLE_FILE",
      );
    for (const line of ["!darwin", "!darwin && !linux", "unix && !darwin"])
      expect(fallback("unsupported", `//go:build ${line}\n\n`)).toEqual([]);
    for (const [name, line] of [
      ["unsupported", ""],
      ["unsupported", "//go:build linux\n\n"],
      ["unsupported", "//go:build !darwin || cgo\n\n"],
      ["unsupported_linux", "//go:build !darwin\n\n"],
      ["turn", "//go:build !darwin\n\n"],
    ] as const)
      expect(fallback(name, line), `${name} ${line}`).toHaveLength(1);
    expect(found("turn", `type ${type}Rows struct{}`)).toEqual([]);
  });

  it("GO_TEST_ORPHAN pairs tests with sources, platform suffix included", () => {
    expect(
      reportsOf(
        {
          [`${turn}/policy.go`]: "package turn\n",
          [`${turn}/policy_test.go`]:
            "package turn\nfunc TestPolicy(t *testing.T) {}\n",
          [`${turn}/turn_test.go`]: "package turn\n",
          [`${turn}/state_darwin.go`]: "package turn\n",
          [`${turn}/state_darwin_test.go`]:
            "package turn\nfunc TestPolicy(t *testing.T) {}\n",
        },
        "GO_TEST_ORPHAN",
      ),
    ).toEqual([]);
    expect(
      reportsOf(
        {
          [`${turn}/policy.go`]: "package turn\n",
          [`${turn}/policy_darwin_test.go`]: "package turn\n",
          [`${turn}/native_test.go`]: "package turn\n",
          [`${turn}/turn_darwin_test.go`]: "package turn\n",
        },
        "GO_TEST_ORPHAN",
      ),
    ).toEqual([
      {
        code: "GO_TEST_ORPHAN",
        file: `${turn}/native_test.go`,
        detail: "No native.go beside this test",
      },
      {
        code: "GO_TEST_ORPHAN",
        file: `${turn}/policy_darwin_test.go`,
        detail: "No policy_darwin.go beside this test",
      },
      {
        code: "GO_TEST_ORPHAN",
        file: `${turn}/turn_darwin_test.go`,
        detail: "No turn_darwin.go beside this test",
      },
    ]);
  });

  it("GO_TEST_HOLLOW rejects paired files with only helpers or methods", () => {
    const file = `${turn}/probe_darwin_test.go`;
    for (const body of [
      "",
      "// func TestProbe() {}\nfunc helper() {}",
      "func (p Probe) TestProbe() {}",
      "func helper() { TestProbe := func() {} }",
      "func Testhelper() {}",
      "func TestMain(m *testing.M) {}",
      "const doc = `func Example() {}`",
    ])
      denied(
        check({
          [`${turn}/probe_darwin.go`]: behavior,
          [file]: `package turn\n${body}\n`,
        }),
        "GO_TEST_HOLLOW",
        file,
      );
  });

  it("GO_TEST_HOLLOW admits test entry points and package helpers", () => {
    const files = {
      [`${turn}/turn.go`]: behavior,
      [`${turn}/turn_test.go`]: "package turn\nfunc helper() {}\n",
      [`${turn}/probe.go`]: behavior,
      [`${turn}/probe_test.go`]:
        "package turn\nfunc TestMain(M *testing.T) {}\n",
      [`${turn}/read_darwin.go`]: behavior,
      [`${turn}/read_darwin_test.go`]:
        "package turn_test\nfunc FuzzRead(f *testing.F) {}\n",
      [`${turn}/name.go`]: behavior,
      [`${turn}/name_test.go`]:
        "package turn\nfunc BenchmarkName(b *testing.B) {}\n",
      [`${turn}/code.go`]: behavior,
      [`${turn}/code_test.go`]: "package turn\nfunc Example() {}\n",
    };
    expect(check(files).status).toBe(0);
  });

  it("GO_TEST_MISSING requires a test only for files with behavior", () => {
    const declarations = {
      [`${service}/doc.go`]: "// Package turn is a fixture.\npackage turn\n",
      [`${service}/port.go`]:
        'package turn\nimport "context"\ntype Store interface {\n\tLoad(ctx context.Context, id string) (string, error)\n}\ntype Handler func(context.Context) error\n',
      [`${service}/errors.go`]:
        'package turn\nimport "errors"\nvar ErrMissing = errors.New("missing")\n',
      [`${service}/state.go`]:
        "package turn\ntype State struct {\n\tName string\n\tnext func() error\n}\n",
      [`${service}/service.go`]:
        "package turn\ntype Service struct{ store Store }\nfunc NewService(store Store) *Service {\n\treturn &Service{\n\t\tstore: store,\n\t}\n}\n",
      [`${service}/code.go`]:
        'package turn\ntype Code string\nfunc (c Code) Error() string { return string(c) }\nfunc (c Code) String() string {\n\treturn "code:" + string(c)\n}\n',
      [`${service}/cause.go`]:
        "package turn\ntype Cause struct{ err error }\nfunc (c *Cause) Unwrap() error { return c.err }\n",
      [`${service}/policy.go`]: behavior,
      [`${service}/policy_test.go`]:
        "package turn\nfunc TestPolicy(t *testing.T) {}\n",
      "apps/engine/cmd/launcher/main.go":
        "package main\nfunc main() { run() }\n",
    };
    expect(reportsOf(declarations, "GO_TEST_MISSING")).toEqual([]);
    const behaviors = {
      [`${turn}/valid.go`]: behavior,
      [`${turn}/build.go`]:
        "package turn\nfunc NewService() *Service {\n\ts := &Service{}\n\treturn s\n}\n",
      [`${turn}/name.go`]:
        'package turn\nfunc (c Code) String() string {\n\tswitch c {\n\tcase "":\n\t\treturn "empty"\n\t}\n\treturn string(c)\n}\n',
      [`${turn}/accessor.go`]:
        'package turn\nfunc (c Code) Retry() string { return "never" }\n',
      [`${turn}/hook.go`]:
        "package turn\nvar hook = func() error { return nil }\n",
      [`${turn}/start.go`]: "package turn\nfunc init() {}\n",
      [`${turn}/wrap.go`]:
        "package turn\nfunc NewHandler() Handler { return func() error { return nil } }\n",
      [`${turn}/probe_darwin.go`]: behavior,
      [`${turn}/probe_test.go`]: "package turn\n",
    };
    expect(
      reportsOf(behaviors, "GO_TEST_MISSING")
        .map(({ file }) => path.posix.basename(file))
        .sort(),
    ).toEqual([
      "accessor.go",
      "build.go",
      "hook.go",
      "name.go",
      "probe_darwin.go",
      "start.go",
      "valid.go",
      "wrap.go",
    ]);
    expect(
      reportsOf({ [`${turn}/probe_darwin.go`]: behavior }, "GO_TEST_MISSING"),
    ).toEqual([
      {
        code: "GO_TEST_MISSING",
        file: `${turn}/probe_darwin.go`,
        detail: "Behavior without probe_darwin_test.go",
      },
    ]);
  });

  const extra = "GO_SERVICE_EXTRA";
  const useCase = (name: string, rest = "") =>
    `package turn\ntype ${name}Command struct{ ID string }\ntype ${name}Result struct{ ID string }\nfunc (s *Service) ${name}(ctx context.Context, cmd ${name}Command) (*${name}Result, error) { return nil, nil }\n${rest}`;
  const helper = "package turn\nfunc digest(s string) string { return s }\n";
  const door = (method: string) =>
    `package turn\nfunc (r retaining) ${method}(handle string) error { return nil }\ntype retaining struct{ s *Service }\nfunc For(s *Service) retaining { return retaining{s: s} }\n`;

  it.each([
    ["a helper", "digest.go", helper],
    [
      "an adapter over a port",
      "files.go",
      "package turn\ntype files struct{ store Store }\nfunc (f files) Read(name string) ([]byte, error) { return f.store.Read(name) }\n",
    ],
    ["For without the method it is named after", "retain.go", door("Release")],
    [
      "the method without For",
      "retain.go",
      "package turn\ntype retaining struct{}\nfunc (r retaining) Retain() {}\n",
    ],
  ])("GO_SERVICE_EXTRA refuses %s as a file", (_name, file, text) => {
    expect(reportsOf({ [`${service}/${file}`]: text }, extra)).toEqual([
      { code: extra, file: `${service}/${file}`, detail: "No use case" },
    ]);
  });

  const closeRegistry =
    "package turn\nfunc (s *Service) CloseRegistry(ctx context.Context) error { return nil }\n";

  it("GO_SERVICE_EXTRA accepts a word of the operation and refuses an unrelated stem", () => {
    expect(
      reportsOf(
        {
          [`${service}/close.go`]: closeRegistry,
          [`${service}/state.go`]: useCase("ReadTurnState"),
          [`${service}/registry.go`]: closeRegistry,
          [`${service}/open.go`]: closeRegistry,
        },
        extra,
      ),
    ).toEqual([
      {
        code: extra,
        file: `${service}/open.go`,
        detail: "Use case Service.CloseRegistry stands in open.go",
      },
    ]);
  });

  it("GO_OPERATION_NAME blocks a verb without an entity", () => {
    const file = `${service}/close.go`;
    denied(
      check({ [file]: closeRegistry.replace("CloseRegistry", "Close") }),
      "GO_OPERATION_NAME",
      file,
    );
    denied(
      check({ [file]: closeRegistry.replace("CloseRegistry", "URL") }),
      "GO_OPERATION_NAME",
      file,
    );
    expect(check({ [file]: closeRegistry }).status).toBe(0);
    expect(
      check({ [file]: closeRegistry.replace("CloseRegistry", "CloseURL") })
        .status,
    ).toBe(0);
    const handle = (head: string) =>
      `package turn\nimport "context"\ntype ResolveCommand struct{ ID string }\ntype ResolveResult struct{ ID string }\nfunc ${head}(ctx context.Context, cmd ResolveCommand) (*ResolveResult, error) { return nil, nil }\n`;
    for (const head of ["(resolution) Resolve", "Resolve"])
      denied(
        check({ [`${service}/resolve.go`]: handle(head) }),
        "GO_OPERATION_NAME",
        `${service}/resolve.go`,
      );
    expect(
      reportsOf(
        {
          [`${service}/resolve.go`]: handle(
            "(resolution) ResolveSelection",
          ).replaceAll(/Resolve(?=Command|Result)/gu, "ResolveSelection"),
        },
        "GO_OPERATION_NAME",
      ),
    ).toEqual([]);
  });

  it("GO_SERVICE_EXTRA admits use cases and judges service folders only", () => {
    const admitted = {
      [`${service}/open.go`]: useCase("OpenTurn", helper.slice(13)),
      [`${service}/closeall_darwin.go`]: useCase("CloseAll"),
      [`${service}/retain.go`]: door("Retain"),
      [`${service}/service.go`]: `package turn\ntype Service struct{}\nfunc New() *Service { return &Service{} }\n${helper.slice(13)}`,
      [`${service}/digest_test.go`]: helper,
      "apps/engine/modules/chat/app/capabilities/digest/digest.go": helper,
    };
    expect(reportsOf(admitted, extra)).toEqual([]);
  });

  it("GO_SERVICE_EXTRA lets a baseline row admit its file alone", () => {
    const row = {
      code: extra,
      file: `${service}/digest.go`,
      detail: "No use case",
    };
    const files = {
      [row.file]: helper,
      [enforcementFile]: enforcement({ baseline: [row] }),
    };
    const refused = (given: Record<string, string>) =>
      check(given).report.violations.filter(
        ({ code, detail }) => code === extra || detail.startsWith(extra),
      );
    expect(refused(files)).toEqual([]);
    const added = `${service}/names.go`;
    expect(refused({ ...files, [added]: helper })).toEqual([
      expect.objectContaining({ file: added }),
    ]);
  });

  const oneLine = "GO_ONE_LINE";
  // An adapter may import what a getter names: no pure-layer rule joins in.
  const written = "apps/engine/modules/chat/infra/store/store.go";
  const refusedIn = (declaration: string, file = written) =>
    reportsOf(
      {
        [file]: `package store\nimport (\n\t"time"\n\tother "pkg/other"\n)\n${declaration}\n`,
      },
      oneLine,
    ).map(({ detail }) => detail.split(" stands on one line")[0]);

  it.each([
    ["a statement", "func f() { g() }", "f"],
    ["a result with a parameter", "func f(a int) int { return a }", "f"],
    ["a call", "func (c C) F() int { return c.f() }", "C.F"],
    ["a conversion", "func (c Code) Error() string { return string(c) }", null],
    ["an operator", "func (c C) F() bool { return c.n > 0 }", "C.F"],
    ["a negation", "func (c C) F() bool { return !c.ok }", "C.F"],
    ["a sign", "func f() int { return -1 }", "f"],
    ["a sum of numbers", "func f() int { return 0xFE + 1 }", "f"],
    ["a named result", "func f() (n int) { return n }", "f"],
    ["the first of named results", "func f() (n, m int) { return n }", "f"],
    ["a named slice", "func f() (n []int) { return n }", "f"],
    ["a result named as an import", "func f() (time C) { return time.N }", "f"],
    ["a composite literal", "func f() C { return C{} }", "f"],
    ["an index", "func (c C) F() int { return c.a[0] }", "C.F"],
    ["an address", "func (c *C) F() *int { return &c.n }", "C.F"],
    ["a dereference", "func (c *C) F() C { return *c }", "C.F"],
    ["the receiver itself", "func (c C) F() C { return c }", "C.F"],
    ["a path of no import", "func (C) F() int { return d.n }", "C.F"],
    ["two values", "func f() (int, int) { return 1, 2 }", "f"],
    ["two statements", "func f() int { g(); return 1 }", "f"],
    ["a function value", "func f() func() { return func() {} }", "f"],
    ["a generic method", "func (l *L[T]) Add(v T) { l.all = v }", "L.Add"],
  ])("GO_ONE_LINE refuses %s", (_name, declaration, owner) => {
    expect(refusedIn(declaration)).toEqual([
      `Function ${owner ?? "Code.Error"}`,
    ]);
  });

  it.each([
    ["an empty body", "func (c C) F(a int) {}"],
    ["a body of a comment", "func f() { /* nothing */ }"],
    ["a field", "func (c C) F() int { return c.a }"],
    ["a field path", "func (c *C) F() int { return c.a.b }"],
    ["a field of a generic", "func (c *C[T]) F() T { return c.a }"],
    ["a constant", "func (C) F() int { return limit }"],
    ["nil", "func (c *C) F() error { return nil }"],
    ["a string", 'func (C) F() string { return "a b" }'],
    ["a rune", "func f() rune { return 'a' }"],
    ["a number", "func f() float64 { return 1.5e-3 }"],
    ["a hexadecimal number", "func f() int { return 0x1F }"],
    ["a hexadecimal fraction", "func f() float64 { return 0x1p-2 }"],
    ["a binary number", "func f() int { return 0b1_0 }"],
    ["an imaginary number", "func f() complex128 { return 2i }"],
    ["a number of a named result", "func f() (n int) { return 1 }"],
    ["a result in parentheses", "func f() (time.Duration) { return limit }"],
    ["a generic result in parentheses", "func f() (C[int]) { return limit }"],
    ["a name of a package", "func f() int { return time.Second }"],
    ["a name of a renamed import", "func f() error { return other.ErrGone }"],
    ["a body on lines of its own", "func f() {\n\tg()\n}"],
    ["a function literal in a body", "func f() {\n\tg(func() { h() })\n}"],
    ["a function literal of a package", "var f = func() { g() }"],
    ["a declaration without a body", "func f(a int) int"],
  ])("GO_ONE_LINE admits %s", (_name, declaration) => {
    expect(refusedIn(declaration)).toEqual([]);
  });

  it("GO_ONE_LINE judges written production Go of the engine and the kits", () => {
    const text = "package main\nfunc f() { g() }\n";
    const header = "// Code generated by hand. DO NOT EDIT.\n\n";
    const judged = [
      "apps/engine/boot/app.go",
      "cmd/dev/main.go",
      "pkg/limit/limit.go",
    ];
    const found = reportsOf(
      {
        ...Object.fromEntries(judged.map((file) => [file, text])),
        "pkg/limit/limit_test.go": text,
        "pkg/limit/names.go": header + text,
        "gen/desktop/v1/desktop.go": text,
      },
      oneLine,
    );
    expect(found.map(({ file }) => file)).toEqual(judged);
  });

  it("GO_ONE_LINE leaves out the compiler inputs that the shell platform pins", () => {
    const directory = "apps/engine/modules/computer/infra/process";
    const text = "package process\nfunc f() { g() }\n";
    const files = {
      [`${directory}/anchor.go`]: text,
      [`${directory}/started.go`]: text,
    };
    const judged = (pinned: string[]) =>
      reportsOf(
        {
          ...files,
          "tooling/shell-platform.json": JSON.stringify({
            compilerInputs: pinned.map((path) => ({ path })),
          }),
        },
        oneLine,
      ).map(({ file }) => file);
    expect(judged([`${directory}/anchor.go`])).toEqual([
      `${directory}/started.go`,
    ]);
    expect(judged([])).toEqual(Object.keys(files));
  });

  it("GO_ONE_LINE blocks in a migrated scope", () => {
    denied(
      check({
        [written]: "package store\nfunc f() { g() }\n",
        [enforcementFile]: enforcement({
          migrated: migrate(oneLine, "chat"),
        }),
      }),
      oneLine,
      written,
    );
  });

  it("GO_BOOT_TEST rejects boot tests and test data", () => {
    expect(
      reportsOf(
        { "apps/engine/boot/app.go": "package boot\n" },
        "GO_BOOT_TEST",
      ),
    ).toEqual([]);
    expect(
      reportsOf(
        {
          "apps/engine/boot/app.go": "package boot\n",
          "apps/engine/boot/boot_test.go": "package boot\n",
          "apps/engine/boot/testdata/source.json": "{}\n",
        },
        "GO_BOOT_TEST",
      ),
    ).toEqual([
      {
        code: "GO_BOOT_TEST",
        file: "apps/engine/boot/boot_test.go",
        detail:
          "Boot only configures and assembles, so it has no tests: a rule belongs to its module, whole-graph tests live under tests/",
      },
      {
        code: "GO_BOOT_TEST",
        file: "apps/engine/boot/testdata",
        detail: "Boot has no test data",
      },
    ]);
  });

  const containerStems = [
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
  ];

  it("GO_BOOT_FILE admits only the module files, their subjects and the roots", () => {
    const valid = Object.fromEntries([
      ...["app", "commands", "server"].map((stem) => [
        `apps/engine/boot/${stem}.go`,
        "package boot\n",
      ]),
      ...containerStems.map((stem) => [
        `apps/engine/boot/container/${stem}.go`,
        "package container\n",
      ]),
    ]);
    expect(reportsOf(valid, "GO_BOOT_FILE")).toEqual([]);
    expect(reportsOf(valid, "GO_FILE_WORD")).toEqual([]);
    const retired = [
      "newchat",
      "newcomputer",
      "newservices",
      "newtask",
      "recovery",
      "release",
      "slot",
      "storage",
    ];
    const oldFiles = retired.map(
      (stem) => `apps/engine/boot/container/${stem}.go`,
    );
    const oldRoot = Object.fromEntries(
      oldFiles.map((file) => [file, "package container\n"]),
    );
    expect(reportsOf(oldRoot, "GO_BOOT_FILE").map((row) => row.file)).toEqual(
      oldFiles,
    );
    const set = "app.go, commands.go, server.go";
    const containers = containerStems.map((stem) => `${stem}.go`).join(", ");
    expect(
      reportsOf(
        {
          "apps/engine/boot/wiring.go": "package boot\n",
          "apps/engine/boot/chat_darwin.go": "package boot\n",
          // Every composition moved to the container: its boot file is refused.
          "apps/engine/boot/boot.go": "package boot\n",
          "apps/engine/boot/chat.go": "package boot\n",
          "apps/engine/boot/computer.go": "package boot\n",
          "apps/engine/boot/release.go": "package boot\n",
          "apps/engine/boot/task.go": "package boot\n",
          "apps/engine/boot/container/custody.go": "package container\n",
          "apps/engine/boot/container/serve_darwin.go": "package container\n",
          "apps/engine/boot/bind/chat.go": "package bind\n",
          "apps/engine/boot/container/area/release.go": "package area\n",
          "apps/engine/boot/wiring/release.go": "package wiring\n",
        },
        "GO_BOOT_FILE",
      ),
    ).toEqual(
      [
        [
          "apps/engine/boot/bind/chat.go",
          "Boot holds only the subpackages apps/engine/boot/container and apps/engine/boot/launcher",
        ],
        ["apps/engine/boot/boot.go", `Boot holds only ${set}`],
        ["apps/engine/boot/chat.go", `Boot holds only ${set}`],
        ["apps/engine/boot/chat_darwin.go", `Boot holds only ${set}`],
        ["apps/engine/boot/computer.go", `Boot holds only ${set}`],
        [
          "apps/engine/boot/container/area/release.go",
          "Boot holds only the subpackages apps/engine/boot/container and apps/engine/boot/launcher",
        ],
        [
          "apps/engine/boot/container/custody.go",
          `A container holds only ${containers}`,
        ],
        [
          "apps/engine/boot/container/serve_darwin.go",
          `A container holds only ${containers}`,
        ],
        ["apps/engine/boot/release.go", `Boot holds only ${set}`],
        ["apps/engine/boot/task.go", `Boot holds only ${set}`],
        ["apps/engine/boot/wiring.go", `Boot holds only ${set}`],
        [
          "apps/engine/boot/wiring/release.go",
          "Boot holds only the subpackages apps/engine/boot/container and apps/engine/boot/launcher",
        ],
      ].map(([file, detail]) => ({ code: "GO_BOOT_FILE", file, detail })),
    );
  });

  it("GO_BOOT_TEST refuses a test of the container", () => {
    const code = "package container\n";
    const found = {
      "apps/engine/boot/container/commands.go": code,
      "apps/engine/boot/container/commands_test.go": code,
      "apps/engine/boot/container/container_test.go": code,
      "apps/engine/boot/container/testdata/source.json": "{}\n",
    };
    expect(reportsOf(found, "GO_BOOT_TEST").map(({ file }) => file)).toEqual([
      "apps/engine/boot/container/commands_test.go",
      "apps/engine/boot/container/container_test.go",
      "apps/engine/boot/container/testdata",
    ]);
    expect(reportsOf(found, "GO_TEST_MISSING")).toEqual([]);
  });
  it("GO_BOOT_LOGIC gives a container the boot limits with unexported areas", () => {
    const found = (files: Record<string, string>) =>
      reportsOf(files, "GO_BOOT_LOGIC").map(
        ({ detail, amount }) => `${detail}: ${amount}`,
      );
    const areas = `package container
type releaseArea struct{ buildID string }
type recoveryArea struct{}
type (
\tchatArea struct{}
\ttaskArea[T any] struct{ value T }
\tpairArea[K, V any] struct{ key K }
\tlistArea[S ~[]E, E any] struct{ list S }
)
func (a *releaseArea) service() *Service { return NewService(a.buildID) }
`;
    expect(found({ "apps/engine/boot/container/commands.go": areas })).toEqual(
      [],
    );
    const open = `package container
type Container struct{}
type (
\tarea struct{}
\tstems [2]string
\tbuild func()
\talias = struct{}
\tKept[T any] struct{ value T }
\towners []struct{}
\tpair [2]struct{}
\tsized [size]struct{}
\tdoubled [size * 2]struct{}
)
`;
    expect(found({ "apps/engine/boot/container/commands.go": open })).toEqual([
      "container types other than unexported structs: 9",
    ]);
    const logic = `package container
func run(modes []string) {
\tfor _, mode := range modes {
\t\tswitch mode {
\t\t}
\t}
\tif len(modes) == 0 {
\t\tgo serve()
\t}
\tselect {}
}
`;
    expect(found({ "apps/engine/boot/container/serve.go": logic })).toEqual([
      "conditions other than err != nil: 1",
      "for statements: 1",
      "go statements: 1",
      "select statements: 1",
      "switch statements: 1",
    ]);
    expect(
      found({
        "apps/engine/boot/container/newtask.go":
          "package container\n" + "// line\n".repeat(400),
      }),
    ).toEqual(["lines beyond the 400-line budget: 1"]);
  });

  it("GO_BOOT_LOGIC admits each serve owner only as a struct in its file", () => {
    const found = (files: Record<string, string>) =>
      reportsOf(files, "GO_BOOT_LOGIC").map(
        ({ file, amount }) => `${file}: ${amount}`,
      );
    const owners = {
      chatingress: ["ChatIngress"],
      computeringress: ["ComputerIngress"],
      connector: ["Connector", "ConnectorParts"],
    };
    expect(
      found(
        Object.fromEntries(
          Object.entries(owners).map(([stem, names]) => [
            `apps/engine/boot/container/${stem}.go`,
            "package container\n" +
              names.map((name) => `type ${name} struct{}\n`).join(""),
          ]),
        ),
      ),
    ).toEqual([]);
    expect(
      found({
        // Another file's owner, another exported type and another shape.
        "apps/engine/boot/container/chat.go":
          "package container\ntype ChatIngress struct{}\n",
        "apps/engine/boot/container/computer.go":
          "package container\ntype ComputerIngress struct{}\n",
        "apps/engine/boot/container/connectorcalls.go":
          "package container\ntype Connector struct{}\n",
        "apps/engine/boot/container/serve.go":
          "package container\ntype (\n\tcontainer struct{}\n\tContainer struct{}\n)\n",
        "apps/engine/boot/container/connector.go":
          "package container\ntype (\n\tTaskProfile struct{}\n\tSlot struct{}\n)\n",
        "apps/engine/boot/container/task.go":
          "package container\ntype TaskProfile = taskProfile\n",
      }),
    ).toEqual([
      "apps/engine/boot/container/chat.go: 1",
      "apps/engine/boot/container/computer.go: 1",
      "apps/engine/boot/container/connector.go: 2",
      "apps/engine/boot/container/connectorcalls.go: 1",
      "apps/engine/boot/container/serve.go: 1",
      "apps/engine/boot/container/task.go: 1",
    ]);
  });

  it("GO_BOOT_LOGIC keeps components in areas and areas in start", () => {
    const found = (files: Record<string, string>) =>
      reportsOf(
        { ...files, "pkg/assembly/once.go": "package assembly\n" },
        "GO_BOOT_LOGIC",
      ).map(({ file, detail, amount }) => `${file}: ${detail}: ${amount}`);
    const keeper = '"github.com/legrch/farol/pkg/assembly"';
    const areas = `package container
import ${keeper}
type container struct {
\towners
}
type owners struct{ store *Store }
type storageArea struct {
\towned *owners
\tstages assembly.Lazy[*Owner]
}
type chatArea[T any] struct {
\tstores *storageArea
\tsessions assembly.Once[T]
}
func (r *container) start() {
\tstores := &storageArea{}
\tchats := &chatArea[int]{stores: stores}
\tr.open(chats)
}
func (r *container) open(chats *chatArea[int]) { chats.openHistory() }
func (a *chatArea[T]) other() { _ = &storageArea{} }
func (s *ComputerIngress) other() { _ = &storageArea{} }
`;
    expect(found({ "apps/engine/boot/container/serve.go": areas })).toEqual([]);
    const held = `package container
import kept ${keeper}
type (
\tcontainer struct{ storageArea }
\towners struct{ chats *chatArea }
\tingress struct{ once kept.Once[int] }
\tholder struct{ nested struct{ lazy kept.Lazy[int] } }
\tlisted[T any] struct{ all []*chatArea }
)
`;
    expect(found({ "apps/engine/boot/container/serve.go": held })).toEqual([
      "apps/engine/boot/container/serve.go: structs that keep components outside an area: 5",
    ]);
    const built = `package container
func (r *container) Methods() { _ = (&taskArea{owned: &r.owners}).codexRead() }
func (r container) Close() { _ = new(storageArea) }
func (r *container) release() { newChatAreas(r).close() }
func (r *container) later() { var kept computerArea; kept.ingress() }
`;
    expect(found({ "apps/engine/boot/container/task.go": built })).toEqual([
      "apps/engine/boot/container/task.go: container methods beside start that name an area: 4",
    ]);
  });

  it("GO_BOOT_LOGIC allows composition and error returns only", () => {
    const composition = `package boot
import "errors"
type chatModule struct{ root string }
func (m *chatModule) service() (*Service, error) {
\tstore, err := open(m.root)
\tif err != nil {
\t\treturn nil, err
\t}
\tif err := store.Check(); err != nil {
\t\treturn nil, errors.Join(err)
\t}
\treturn NewService(store), nil
}
`;
    expect(
      reportsOf({ "apps/engine/boot/chat.go": composition }, "GO_BOOT_LOGIC"),
    ).toEqual([]);
    const logic = `package boot
type chatModule struct{}
type helper struct{}
func run(modes []string, ch chan int) {
\tfor _, mode := range modes {
\t\tswitch mode {
\t\tcase "serve":
\t\t\tgo serve()
\t\t}
\t}
\tselect {
\tcase <-ch:
\t}
\tif len(modes) == 0 {
\t\treturn
\t}
}
`;
    expect(
      reportsOf({ "apps/engine/boot/chat.go": logic }, "GO_BOOT_LOGIC").map(
        ({ detail, amount }) => `${detail}: ${amount}`,
      ),
    ).toEqual([
      "conditions other than err != nil: 1",
      "for statements: 1",
      "go statements: 1",
      "select statements: 1",
      "switch statements: 1",
      "top-level types beyond one namespace type: 1",
    ]);
    expect(
      reportsOf(
        {
          "apps/engine/boot/task.go":
            "package boot\n" + "// line\n".repeat(400),
        },
        "GO_BOOT_LOGIC",
      ).map(({ detail, amount }) => `${detail}: ${amount}`),
    ).toEqual(["lines beyond the 400-line budget: 1"]);
    const compound = `package boot
type taskModule struct{}
func (m *taskModule) open(ok bool) error {
\tif v, err := load(); err != nil {
\t\treturn err
\t}
\tif ok || err != nil {
\t\treturn nil
\t}
\tif err != nil && ok {
\t\treturn nil
\t}
\tif err := load(a || b); err != nil {
\t\treturn err
\t}
\tif v.ok; err != nil {
\t\treturn err
\t}
\tif v, err := store.Open(m.root, clock.System{}); err != nil {
\t\treturn err
\t}
\tif err := run(func() error { return nil }); err != nil {
\t\treturn err
\t}
\tif v, err := open(load()); err != nil {
\t\treturn err
\t}
\tif err := open().Close(); err != nil {
\t\treturn err
\t}
\tif v, ok := open(); err != nil {
\t\treturn err
\t}
\treturn nil
}
`;
    expect(
      reportsOf({ "apps/engine/boot/task.go": compound }, "GO_BOOT_LOGIC").map(
        ({ detail, amount }) => `${detail}: ${amount}`,
      ),
    ).toEqual(["conditions other than err != nil: 8"]);
  });

  const roles = [
    ["app/capabilities/guard", "guard", "capability", "Capability", ""],
    [
      "inbound/rpc/turn",
      "turn",
      "server",
      "Server",
      "func (s *Server) Register(mux *Mux) {}\n",
    ],
  ];

  it.each(roles)(
    "GO_ROLE_FILE admits and requires the role file of %s",
    (at, name, stem, type, own) => {
      const directory = `apps/engine/modules/chat/${at}`;
      const file = `${directory}/${stem}.go`;
      const read = `${directory}/read.go`;
      const open = `package ${name}\ntype ${type} struct{}\n`;
      const make = `func New() (*${type}, error) { return &${type}{}, nil }\n`;
      const role = open + make + own;
      const found = (files: Record<string, string>) =>
        reportsOf(files, "GO_ROLE_FILE").map(({ file, detail }) => [
          file,
          detail,
        ]);
      const methods = (...names: string[]) =>
        names.map((method) => `func (r *${type}) ${method}() {}\n`).join("");
      // Private helpers and the methods of other types stand where they serve.
      expect(
        found({
          [file]: role + methods("close"),
          [read]: `package ${name}\ntype Page struct{}\nfunc (Page) Size() {}\nfunc (Page) Next() {}\n${methods("Read", "decode")}`,
          [`${directory}/list.go`]: `package ${name}\n${methods("List")}`,
        }),
      ).toEqual([]);
      expect(found({ [read]: role })).toEqual([
        [directory, `Missing ${stem}.go`],
      ]);
      expect(found({ [file]: `package ${name}\n${make}${own}` })).toEqual([
        [file, `${stem}.go declares no type ${type}`],
      ]);
      // Neither a method named New, nor a constructor in another file, nor one
      // of something else is the constructor of the role.
      for (const other of [
        `func (*${type}) New() *${type} { return nil }\n`,
        "func New() *Other { return nil }\n",
        "",
      ])
        expect(
          found({
            [file]: open + other + own,
            [read]: `package ${name}\n${make}`,
          }),
        ).toContainEqual([
          file,
          `${stem}.go declares no New that returns *${type}`,
        ]);
      expect(
        found({
          [file]: role + methods("Read"),
          [read]: `package ${name}\n${methods("List", "Search")}`,
        }),
      ).toEqual(
        [
          [file, "Belongs in its own file: Read"],
          [read, "One file for each method: List, Search"],
        ].sort(),
      );
    },
  );

  it("GO_ROLE_FILE keeps a service operation with its input and result", () => {
    const directory = "apps/engine/modules/chat/app/services/turn";
    const read = `${directory}/read.go`;
    const send = `${directory}/send.go`;
    const policy = `${directory}/policy.go`;
    const query =
      "type (\nReadTurnQuery struct{}\nReadTurnResult struct{}\n)\n";
    const command =
      "type SendTurnCommand struct{}\ntype SendTurnResult struct{}\n";
    const reader =
      "func (Service) ReadTurn(ctx context.Context, q ReadTurnQuery) (*ReadTurnResult, error) { return nil, nil }\n";
    const sender =
      "func (s *Service) SendTurn(ctx context.Context, c SendTurnCommand) (*SendTurnResult, error) { return nil, nil }\n";
    const helpers =
      "type Service struct{}\nfunc (*Service) check() {}\ntype Other struct{}\nfunc (Other) ReadTurn() {}\nfunc (Other) SendTurn() {}\n";
    const found = (a: string, b: string, other = "") =>
      reportsOf(
        {
          [read]: `package turn\n${a}`,
          [send]: `package turn\n${b}`,
          [policy]: `package turn\n${helpers}${other}`,
        },
        "GO_ROLE_FILE",
      ).map(({ file, detail }) => [file, detail]);
    expect(found(query + reader, command + sender)).toEqual([]);
    expect(found(query + reader + command + sender, "")).toEqual([
      [read, "One file for each method: ReadTurn, SendTurn"],
    ]);
    expect(found(reader, sender, query + command)).toEqual(
      [
        [policy, "ReadTurnQuery belongs with Service.ReadTurn in read.go"],
        [policy, "ReadTurnResult belongs with Service.ReadTurn in read.go"],
        [policy, "SendTurnCommand belongs with Service.SendTurn in send.go"],
        [policy, "SendTurnResult belongs with Service.SendTurn in send.go"],
      ].sort(),
    );
  });

  it("GO_ROLE_FILE asks a server for Register in server.go", () => {
    const directory = "apps/engine/modules/chat/inbound/rpc/turn";
    const role =
      "package turn\ntype Server struct{}\nfunc New() *Server { return &Server{} }\n";
    const register = "func (s *Server) Register(mux *Mux) {}\n";
    for (const files of [
      { [`${directory}/server.go`]: role },
      {
        [`${directory}/server.go`]: role,
        [`${directory}/mapping.go`]: `package turn\n${register}`,
      },
      {
        [`${directory}/server.go`]: `${role}func Register(mux *Mux) {}\n`,
      },
    ])
      expect(reportsOf(files, "GO_ROLE_FILE")).toEqual([
        {
          code: "GO_ROLE_FILE",
          file: `${directory}/server.go`,
          detail: "server.go declares no Server.Register",
        },
      ]);
  });

  it("GO_PORT_NAME rejects reserved suffixes on port types alone", () => {
    const file = "apps/engine/modules/task/app/ports/client/task.go";
    const names = [
      "TaskKey",
      "TaskLookup",
      "TaskClaim",
      "TaskProof",
      "TaskFilter",
      "TaskQuery",
      "TaskCommand",
      "TaskRequest",
      "TaskResponse",
      "TaskOutcome",
    ];
    const found = check({
      [enforcementFile]: enforcement({
        migrated: migrate("GO_PORT_NAME", "task"),
      }),
      [file]: `package client
type (
${names.map((name) => `  ${name} = string`).join("\n")}
  QueryParams struct{ Key string }
  TaskResult interface{ ReadRequest() error }
)
`,
      "apps/engine/modules/task/app/services/task/task.go":
        "package task\ntype TaskCommand struct{}\n",
    });
    expect(found.status).toBe(1);
    expect(
      found.report.violations
        .filter(({ code }) => code === "GO_PORT_NAME")
        .map(({ detail }) => detail)
        .sort(),
    ).toEqual(
      names.map((name) => `Port type ${name} ends in a reserved suffix`).sort(),
    );
  });

  it("GO_PORT_METHOD gives every port one input and one result", () => {
    const at = "apps/engine/modules/task/app/ports";
    const port = (name: string) => `package ${name}
import (
\t"context"
\t"time"
)
type Tasks[T any] interface {
\tRenameTask(ctx context.Context, from, to string) error
\tReadTask(context.Context, string) (string, error)
\tEachTask(ctx context.Context, id string, visit func(a, b int) error) error
\tSaveTask(
\t\tcontext.Context, map[string]int, []byte,
\t) error
\tClose() error
\tOpenTask() (id string, ok bool, err error)
\tStartTimer() (<-chan time.Time, func() bool)
\tStartTicker() (<-chan time.Time, func())
\tWithTimeout(context.Context, time.Duration) (context.Context, context.CancelFunc)
\tWatchTask() (<-chan time.Time, bool)
\tWatchLines() (<-chan string, func())
\tWatchWaits() (<-chan time.Duration, func() bool)
\tWatchLimit() (<-chan time.Time, func() error)
\tReadPair() (first, last T, err error)
}
type Before struct{ Rename func(a, b string) }
`;
    const files = {
      [`${at}/repo/task.go`]: port("repo"),
      [`${at}/client/task.go`]: port("client"),
    };
    const found = check({
      ...files,
      [enforcementFile]: enforcement({
        migrated: migrate("GO_PORT_METHOD", "task"),
      }),
    });
    expect(found.status).toBe(1);
    const failures = found.report.violations.filter(
      ({ code }) => code === "GO_PORT_METHOD",
    );
    for (const file of Object.keys(files))
      expect(
        failures
          .filter((item) => item.file === file)
          .map(({ detail }) => detail)
          .sort(),
      ).toEqual(
        [
          "Tasks.RenameTask takes 2 values: give it one struct RenameTaskParams",
          "Tasks.SaveTask takes 2 values: give it one struct SaveTaskParams",
          "Tasks.OpenTask returns 2 values: give it one result besides error",
          "Tasks.WatchTask returns 2 values: give it one result besides error",
          "Tasks.WatchLines returns 2 values: give it one result besides error",
          "Tasks.WatchWaits returns 2 values: give it one result besides error",
          "Tasks.WatchLimit returns 2 values: give it one result besides error",
          "Tasks.ReadPair returns 2 values: give it one result besides error",
        ].sort(),
      );
    expect(check(files).report.report.counts.GO_PORT_METHOD).toEqual({
      task: 16,
    });
  });

  it("GO_PORT_METHOD wants what a repository keeps in the name of its methods", () => {
    const at = "apps/engine/modules/task/app/ports";
    const files = {
      [`${at}/repo/task.go`]: `package repo
import "context"
type Tasks interface {
\tSave(context.Context) error
\tLoadTask(context.Context) error
\tSaveURL(context.Context) error
\tClose() error
\tBegin(context.Context) (Work, error)
\tWithFile(fn func(File) error) error
}
type Work interface{ Commit() error }
type File interface{ Sync() error }
type Lease interface{ Release() error }
type Held struct{ Lease Lease }
type Loose interface{ Release() error }
type Config interface{ Save() error }
type Guard interface{ Verify() error }
type SaveWorkParams struct{ Guard Guard }
type Works interface {
\tLease(context.Context) (*Held, error)
\tSaveWork(SaveWorkParams) error
}
`,
      [`${at}/client/task.go`]: `package client
type Runner interface{ Run() error }
type Model struct{ Config []byte }
type Models interface{ Find(Config int) (Loose int, err error) }
`,
      "apps/engine/modules/chat/app/ports/repo/task.go": `package repo
type Work interface{ Commit() error }
`,
    };
    const found = check({
      ...files,
      [enforcementFile]: enforcement({
        migrated: migrate("GO_PORT_METHOD", "chat", "task"),
      }),
    });
    expect(found.status).toBe(1);
    expect(
      found.report.violations
        .filter(({ code }) => code === "GO_PORT_METHOD")
        .map(({ file, detail }) => `${file.split("/")[3]} ${detail}`)
        .sort(),
    ).toEqual([
      "chat Work.Commit must name a verb and what the store keeps",
      "task Config.Save must name a verb and what the store keeps",
      "task Loose.Release must name a verb and what the store keeps",
      "task Tasks.Begin must name a verb and what the store keeps",
      "task Tasks.Save must name a verb and what the store keeps",
      "task Works.Lease must name a verb and what the store keeps",
    ]);
  });

  it("GO_FILE_WORD admits one word of a repository method for its file", () => {
    const at = "apps/engine/modules/task/infra/repos/task";
    const found = check({
      [`${at}/append.go`]:
        "package task\nfunc (r *Repo) AppendEntries() error { return nil }\n",
      [`${at}/prune.go`]:
        "package task\nfunc (r *Repo) pruneEntries() error { return nil }\n",
      [`${at}/trim.go`]:
        "package task\nfunc TrimEntries() error { return nil }\n",
      [`${at}/mixed.go`]:
        "package task\nfunc (r *Repo) ReadEntries() error { return nil }\n",
      [enforcementFile]: enforcement({
        migrated: migrate("GO_FILE_WORD", "task"),
      }),
    });
    expect(
      found.report.violations
        .filter(({ code }) => code === "GO_FILE_WORD")
        .map(({ file }) => file)
        .sort(),
    ).toEqual([`${at}/mixed.go`, `${at}/prune.go`, `${at}/trim.go`]);
  });

  it("GO_DOMAIN_ENTITY keeps the fields of an entity private", () => {
    const entity = "apps/engine/modules/task/domain/task/task.go";
    const found = check({
      [entity]: `package task
import "time"
type Task struct {
\tID, name string
\trun struct{ Phase string }
\tuntil time.Time; Until time.Time
\t*Owner
\tclock.Clock
\t*fence.Fence
}
type Owner struct{ Name string }
type Stored struct{ ID string }
type Label struct{ Text string }
func New(id string) (Task, error) { return Task{}, nil }
func Rehydrate(s Stored) (*Task, error) { return nil, nil }
func NewLabel(text string) Label { return Label{} }
func (o Owner) New() Label { return Label{} }
`,
      "apps/engine/modules/task/domain/page/page.go": `package page
type Page[T any] struct{ Items []T }
func New[T any](items []T) *Page[T] { return nil }
`,
      "apps/engine/modules/task/app/services/task/service.go": `package task
type Deps struct{ Name string }
type Service struct{ Deps Deps }
func New(d Deps) *Service { return nil }
`,
    }).report.violations.filter(({ code }) => code === "GO_DOMAIN_ENTITY");
    const open = (name: string, file = entity) => [
      file,
      `${name} is an open field of an entity: make it private and give a getter or a method`,
    ];
    expect(found.map(({ file, detail }) => [file, detail])).toEqual([
      open("Page.Items", "apps/engine/modules/task/domain/page/page.go"),
      open("Task.ID"),
      open("Task.Until"),
      open("Task.Owner"),
      open("Task.Clock"),
      open("Task.Fence"),
    ]);
  });

  it("GO_DOMAIN_ERROR keeps the errors of a domain in its one file", () => {
    const at = "apps/engine/modules/chat/domain";
    const files = {
      [`${at}/errors.go`]: `package domain
import "errors"
var ErrNotFound = errors.New("NOT_FOUND")
`,
      [`${at}/turn/turn.go`]: `package turn
import (
	"errors"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)
func Read() error {
	var cause = errors.New("cause")
	return errors.Join(domain.ErrNotFound, cause)
}
`,
    };
    const found = (given: Record<string, string>) =>
      check(given)
        .report.violations.filter(({ code }) => code === "GO_DOMAIN_ERROR")
        .map(({ file, detail }) => [file, detail]);
    expect(found(files)).toEqual([]);
    const own = "github.com/legrch/farol/apps/engine/modules/chat/domain/turn";
    expect(
      found({
        [`${at}/errors.go`]: `package domain
import "${own}"
var Errors = turn.Errors
`,
        [`${at}/policy.go`]: "package domain\n",
        [`${at}/turn/turn.go`]: `package turn
import (
	"errors"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)
var ErrAlone = errors.New("ALONE")
var (
	// errGrouped is private and still an error of the domain.
	errGrouped = failure.New(failure.Refused, "GROUPED")
	ErrTyped error = errors.New("TYPED")
)
type Code string
func (c Code) Error() string { return string(c) }
type Named string
func (n Named) String() string { return string(n) }
type Failure struct{ Code string }
func (f *Failure) Error() string { return f.Code }
`,
      }),
    ).toEqual([
      [`${at}/errors.go`, `errors.go imports no package of a module: ${own}`],
      [`${at}/policy.go`, "Only errors.go lies directly in a domain"],
      [
        `${at}/turn/turn.go`,
        "Code is an error of the domain: it stands in domain/errors.go",
      ],
      [
        `${at}/turn/turn.go`,
        "Failure is an error of the domain: it stands in domain/errors.go",
      ],
      [
        `${at}/turn/turn.go`,
        "ErrAlone is an error of the domain: it stands in domain/errors.go",
      ],
      [
        `${at}/turn/turn.go`,
        "errGrouped is an error of the domain: it stands in domain/errors.go",
      ],
      [
        `${at}/turn/turn.go`,
        "ErrTyped is an error of the domain: it stands in domain/errors.go",
      ],
    ]);
    // No folder of a domain is excepted, the one of processes neither.
    const failure =
      'type Failure struct{}\nfunc (*Failure) Error() string { return "" }\n';
    const domain = "apps/engine/modules/computer/domain";
    expect(
      found({
        [`${domain}/process/refusal.go`]: `package process\n${failure}`,
        [`${domain}/folder/refusal.go`]: `package folder\n${failure}`,
      }),
    ).toEqual([
      [
        `${domain}/folder/refusal.go`,
        "Failure is an error of the domain: it stands in domain/errors.go",
      ],
      [
        `${domain}/process/refusal.go`,
        "Failure is an error of the domain: it stands in domain/errors.go",
      ],
    ]);
  });

  it("GO_ROLE_FILE blocks in a migrated module and asks no other package", () => {
    const missing = "apps/engine/modules/computer/inbound/rpc/turn";
    const result = check({
      [`${missing}/read.go`]: "package turn\n",
      "apps/engine/modules/chat/app/services/turn/create.go": "package turn\n",
      "apps/engine/modules/chat/domain/turn/policy.go": "package turn\n",
      [enforcementFile]: enforcement({
        migrated: migrate("GO_ROLE_FILE", "computer"),
      }),
    });
    denied(result, "GO_ROLE_FILE", missing);
    expect(
      result.report.violations.filter(({ code }) => code === "GO_ROLE_FILE"),
    ).toHaveLength(1);
  });

  it("GO_OPERATION_SHAPE: a result without a field is only the error", () => {
    const empty = "package turn\ntype CloseResult struct{}\n";
    const found = reportsOf(
      {
        "apps/engine/modules/chat/app/services/turn/close.go": empty,
        "apps/engine/modules/chat/app/capabilities/turn/close.go": empty,
        "apps/engine/modules/chat/app/ports/capability/turn.go":
          "package capability\ntype CloseResult struct {\n}\ntype ReadResult[T any] struct{ Value T }\ntype StopResult = struct{}\n",
        "apps/engine/modules/chat/domain/turn/turn.go": empty,
      },
      "GO_OPERATION_SHAPE",
    );
    expect(
      found.map(({ file, detail }) => [file.split("/app/")[1], detail]),
    ).toEqual(
      [
        ["capabilities/turn/close.go", "CloseResult"],
        ["ports/capability/turn.go", "CloseResult"],
        ["ports/capability/turn.go", "StopResult"],
        ["services/turn/close.go", "CloseResult"],
      ].map(([file, name]) => [
        file,
        `${name} has no field: return only the error`,
      ]),
    );
  });

  it("GO_OPERATION_SHAPE refuses empty commands and queries in services", () => {
    const inputs =
      "package turn\ntype (\nCloseRegistryCommand struct{}\nReadTurnQuery = struct{}\n)\n";
    expect(
      reportsOf(
        {
          [`${service}/close.go`]: inputs,
          "apps/engine/modules/chat/app/capabilities/turn/close.go": inputs,
        },
        "GO_OPERATION_SHAPE",
      ).map(({ detail }) => detail),
    ).toEqual([
      "CloseRegistryCommand has no field: take only context.Context",
      "ReadTurnQuery has no field: take only context.Context",
    ]);
  });

  it("GO_OPERATION_SHAPE: Command or Query in, Result or only an error out", () => {
    const valid = `package turn
import "context"
type CreateTurnCommand struct{ Name string }
type CreateTurnResult struct{ ID string }
func (s *Service) CreateTurn(ctx context.Context, cmd CreateTurnCommand) (*CreateTurnResult, error) {
\treturn nil, nil
}
type ListTurnQuery struct{ Limit int }
type ListTurnResult struct{ IDs []string }
func (s *Service) ListTurn(_ context.Context, q ListTurnQuery) (*ListTurnResult, error) { return nil, nil }
func (s *Service) CloseRegistry(ctx context.Context) error { return nil }
func (s *Service) close(id string) error { return nil }
func (r *Runner) Run(id string) error { return nil }
`;
    expect(
      reportsOf(
        {
          [`${service}/create.go`]: valid,
          "apps/engine/modules/chat/app/capabilities/guard/guard.go":
            "package guard\nfunc (g *Service) Admit(id string) error { return nil }\n",
          "apps/engine/modules/chat/inbound/peers/turn/create.go":
            "package turn\ntype CreateTurnRequest struct{}\ntype CreateTurnResponse struct{}\n",
        },
        "GO_OPERATION_SHAPE",
      ),
    ).toEqual([]);
    const invalid = `package turn
import "context"
type ApproveTurnRequest struct{}
func (s *Service) ApproveTurn(ctx context.Context, id string, revision uint64) error {
\treturn nil
}
func (s Service) ReadTurn(ctx context.Context, q ReadTurnQuery) (ReadTurnResult, error) { return ReadTurnResult{}, nil }
func (s *Service) WriteTurn(ctx context.Context, cmd SaveCommand) (*SaveResult, error) { return nil, nil }
func (s *Service) CloseTurn(ctx context.Context, command CloseTurnCommand) (*CloseTurnResult, error) { return nil, nil }
func (s *Service) ListTurn(ctx context.Context, cmd ListTurnQuery) (*ListTurnResult, error) { return nil, nil }
func (s *Service) StopTurn(context.Context, StopTurnCommand) (*StopTurnResult, error) { return nil, nil }
func (s *Service) LookTurn(_ context.Context, _ LookTurnQuery) (*LookTurnResult, error) { return nil, nil }
`;
    expect(
      reportsOf(
        {
          [`${service}/approve.go`]: invalid,
          "apps/engine/modules/chat/inbound/peers/turn/create.go":
            "package turn\ntype (\n\tCreateCommand struct{}\n\tcreateQuery struct{}\n)\n",
        },
        "GO_OPERATION_SHAPE",
      ).map(({ detail }) => detail),
    ).toEqual([
      "Application type ApproveTurnRequest uses a wire suffix; use Command, Query or Result",
      "Service.ApproveTurn must take context.Context alone or (context.Context, ApproveTurnCommand or ApproveTurnQuery) and return (*ApproveTurnResult, error), or error when nothing is worth returning",
      "Service.CloseTurn names its input command; write cmd",
      "Service.ListTurn names its input cmd; write q",
      "Service.ReadTurn must take context.Context alone or (context.Context, ReadTurnCommand or ReadTurnQuery) and return (*ReadTurnResult, error), or error when nothing is worth returning",
      "Service.WriteTurn must take context.Context alone or (context.Context, WriteTurnCommand or WriteTurnQuery) and return (*WriteTurnResult, error), or error when nothing is worth returning",
      "Contract type CreateCommand uses an application suffix; use Request or Response",
    ]);
  });
});

it("excludes only registered ignored child worktrees while retaining parent and unregistered checks", () => {
  const directory = fs.realpathSync(
    fs.mkdtempSync(path.join(os.tmpdir(), "farol-go-worktree-boundary-")),
  );
  const git = (...args: string[]) => {
    const result = spawnSync(
      "git",
      [
        "-c",
        "core.hooksPath=/dev/null",
        "-c",
        "commit.gpgsign=false",
        "-c",
        "user.name=Fixture",
        "-c",
        "user.email=fixture@example.invalid",
        "-C",
        directory,
        ...args,
      ],
      { encoding: "utf8" },
    );
    expect(result.status, result.stderr).toBe(0);
  };
  try {
    git("init", "-q");
    fs.writeFileSync(path.join(directory, "go.mod"), moduleFile);
    fs.writeFileSync(
      path.join(directory, ".gitignore"),
      ".claude/worktrees/\n",
    );
    git("add", ".");
    git("commit", "-qm", "fixture root");
    const child = path.join(directory, ".claude/worktrees/worker");
    git("worktree", "add", "--detach", child, "HEAD");
    const unregistered = path.join(directory, ".claude/worktrees/unregistered");
    fs.mkdirSync(unregistered, { recursive: true });
    fs.writeFileSync(
      path.join(unregistered, "go.mod"),
      "module unregistered\n",
    );
    const bad = "apps/engine/modules/computer/domain/policy/policy.go";
    for (const root of [directory, child]) {
      fs.mkdirSync(path.dirname(path.join(root, bad)), { recursive: true });
      fs.writeFileSync(path.join(root, bad), source("os"));
    }
    const result = spawnSync(
      process.execPath,
      [checker, "--root", directory, "--json"],
      { encoding: "utf8" },
    );
    const report = JSON.parse(result.stdout) as Report;
    expect(result.status).toBe(1);
    expect(report.violations.some((f) => f.file === bad)).toBe(true);
    expect(
      report.violations.some(
        (f) =>
          f.file === ".claude/worktrees/unregistered/go.mod" &&
          f.code === "GO_NESTED_MODULE",
      ),
    ).toBe(true);
    expect(
      report.violations.some((f) =>
        f.file.startsWith(".claude/worktrees/worker/"),
      ),
    ).toBe(false);
  } finally {
    fs.rmSync(directory, { recursive: true, force: true });
  }
});

describe("ADR-0003 module command adapters", () => {
  const commandRules = [
    "GO_PACKAGE_NAME",
    "GO_PACKAGE_DIR",
    "GO_FILE_WORD",
    "GO_CATCH_ALL_NAME",
    "GO_TEST_ORPHAN",
    "GO_TEST_MISSING",
    "GO_DTO_ALIAS",
  ];
  const migratedCommand = enforcement({
    migrated: Object.fromEntries(
      migrationCodes.map((code) => [
        code,
        commandRules.includes(code) ? ["command"] : [],
      ]),
    ),
  });
  const adapter = "apps/engine/modules/release/inbound/cli/launcher";
  const behavior = (name: string) =>
    `package launcher\nfunc ${name}() int { return 0 }\n`;

  it("recognises apps/engine/modules/<module>/inbound/cli/<feature> as a module layer", () => {
    // A command adapter is not unclassified Go, and it sits in a scope of its
    // own so its migration rules can block before the module migrates.
    const result = check({
      [`${adapter}/launcher.go`]: behavior("Run"),
      [`${adapter}/launcher_test.go`]: "package launcher\n",
      [enforcementFile]: migratedCommand,
    });
    expect(result.status, JSON.stringify(result.report)).toBe(0);
    expect(result.report.productionFiles).toBe(1);
  });

  it("blocks names and test pairing in a command adapter from its first file", () => {
    const file = `${adapter}/launchpolicy.go`;
    const result = check({
      [file]: behavior("Run"),
      [enforcementFile]: migratedCommand,
    });
    denied(result, "GO_FILE_WORD", file);
    denied(result, "GO_TEST_MISSING", file);
    const orphan = check({
      [`${adapter}/launcher.go`]: behavior("Run"),
      [`${adapter}/launcher_test.go`]: "package launcher\n",
      [`${adapter}/other_test.go`]: "package launcher\n",
      [enforcementFile]: migratedCommand,
    });
    denied(orphan, "GO_TEST_ORPHAN", `${adapter}/other_test.go`);
    denied(
      check({
        "apps/engine/modules/release/inbound/cli/helper/launcher.go":
          behavior("Run"),
        "apps/engine/modules/release/inbound/cli/helper/launcher_test.go":
          "package helper\n",
        [enforcementFile]: migratedCommand,
      }),
      "GO_CATCH_ALL_NAME",
      "apps/engine/modules/release/inbound/cli/helper",
    );
    denied(
      check({
        [`${adapter}/launcher.go`]: "package other\n",
        [enforcementFile]: migratedCommand,
      }),
      "GO_PACKAGE_DIR",
      adapter,
    );
  });

  it("keeps the same findings a report outside the command scope", () => {
    const file =
      "apps/engine/modules/release/infra/native/launcher/launchpolicy.go";
    const result = check({
      [file]: behavior("Run"),
      [enforcementFile]: migratedCommand,
    });
    expect(result.status, JSON.stringify(result.report)).toBe(1);
    expect(
      result.report.violations.filter(({ code }) => code === "GO_FILE_WORD"),
    ).toEqual([]);
    // Only the unbaselined rows of the unmigrated release scope are reported.
    expect(result.report.violations.map(({ code }) => code)).toEqual(
      Array(result.report.violations.length).fill("GO_REPORT_NEW"),
    );
    const scopes = new Set(
      result.report.report.findings.map(({ scope }) => scope),
    );
    expect([...scopes]).toEqual(["release"]);
  });

  it("assigns a command finding to the command scope, not its module", () => {
    const file = `${adapter}/launchpolicy.go`;
    const result = check({ [file]: behavior("Run") });
    expect(result.status, JSON.stringify(result.report)).toBe(0);
    expect(
      result.report.report.findings.filter(
        ({ code, file: name }) => code === "GO_FILE_WORD" && name === file,
      ),
    ).toEqual([
      {
        code: "GO_FILE_WORD",
        file,
        detail: "File name outside the admitted vocabulary: launchpolicy",
        scope: "command",
      },
    ]);
  });

  it("admits command packages only under a known module", () => {
    for (const file of [
      "apps/engine/modules/other/inbound/cli/launcher/launcher.go",
      "apps/engine/modules/release/inbound/cli.go",
      "apps/engine/modules/release/commands/launcher/launcher.go",
      "command/launcher/launcher.go",
      "transport/command/launcher.go",
    ])
      denied(check({ [file]: "package launcher\n" }), "GO_UNCLASSIFIED", file);
  });

  it("applies no pure-layer rule to a command adapter", () => {
    // The adapter owns the process boundary: it may read streams and the
    // environment through the standard library, like an rpc adapter.
    const result = check({
      [`${adapter}/launcher.go`]:
        'package launcher\nimport ("io"; "os")\nvar _ = io.EOF\nvar _ = os.Args\n',
      [`${adapter}/launcher_test.go`]: "package launcher\n",
      [enforcementFile]: migratedCommand,
    });
    expect(result.status, JSON.stringify(result.report)).toBe(0);
  });
});

describe("ADR-0004 passive ports, capabilities and formats", () => {
  const client = "apps/engine/modules/chat/app/ports/client";
  const repo = "apps/engine/modules/chat/app/ports/repo";
  const scenario = "apps/engine/modules/chat/app/services/start";
  const details = (files: Record<string, string>, code: string) =>
    reportsOf(files, code).map(({ detail }) => detail);
  const inChat = (files: Record<string, string>, code: string) =>
    details(files, code).sort();

  it.each([
    [
      "GO_PORT_SHAPE",
      `${repo}/journal.go`,
      { [`${repo}/journal.go`]: "package repo\nfunc Open() {}\n" },
    ],
    [
      "GO_PORT_IMPORT",
      `${repo}/journal.go`,
      {
        [`${repo}/journal.go`]: `package repo\nimport _ "${prefix}apps/engine/modules/chat/app/ports/client"\n`,
        "apps/engine/modules/chat/app/ports/client/clock.go":
          "package client\n",
      },
    ],
    [
      "GO_CAPABILITY_IMPORT",
      `${scenario}/start.go`,
      {
        [`${scenario}/start.go`]: `package start\nimport _ "${prefix}apps/engine/modules/chat/app/capabilities/consent"\n`,
        "apps/engine/modules/chat/app/capabilities/consent/consent.go":
          "package consent\n",
      },
    ],
    [
      "GO_APP_FORMAT",
      `${scenario}/start.go`,
      {
        [`${scenario}/start.go`]: 'package start\nimport _ "encoding/json"\n',
      },
    ],
    [
      "GO_ERROR_TEXT",
      `${turn}/policy.go`,
      {
        [`${turn}/policy.go`]:
          'package turn\nfunc Valid(err error) bool { return err.Error() == "x" }\n',
      },
    ],
    [
      "GO_ERROR_INLINE",
      `${turn}/policy.go`,
      {
        [`${turn}/policy.go`]:
          'package turn\nimport "errors"\nfunc Valid() error { return errors.New("x") }\n',
      },
    ],
    [
      "GO_CONTRACT_SERVICE",
      "apps/engine/modules/chat/inbound/peers/turn/server.go",
      {
        "apps/engine/modules/chat/inbound/peers/turn/server.go": `package turn\nimport "${prefix}${service}"\ntype Contract struct{ service *turn.Service }\n`,
        [`${service}/create.go`]: "package turn\ntype Service struct{}\n",
      },
    ],
    [
      "GO_PORT_VALUE",
      `${scenario}/start.go`,
      {
        [`${scenario}/start.go`]: `package start\nimport "${prefix}${repo}"\ntype StartResult struct{ Claim repo.Claim }\n`,
        [`${repo}/journal.go`]: "package repo\ntype Claim struct{}\n",
      },
    ],
  ])(
    "%s blocks in a migrated scope and only reports elsewhere",
    (code, file, files: Record<string, string>) => {
      const elsewhere = check(files);
      expect(elsewhere.status, JSON.stringify(elsewhere.report)).toBe(0);
      expect(plain(elsewhere.report.report.findings)).toContainEqual(
        expect.objectContaining({ code, file }),
      );
      denied(
        check({
          ...files,
          [enforcementFile]: enforcement({
            migrated: migrate(code, "chat"),
          }),
        }),
        code,
        file,
      );
    },
  );

  it("GO_PORT_SHAPE rejects behavior, test files and mutable variables", () => {
    for (const directory of [client, repo]) {
      const file = `${directory}/journal.go`;
      expect(
        inChat(
          {
            [file]:
              'package repo\nimport "errors"\ntype Claim struct{}\nfunc Open() {}\nfunc (c *Claim) Valid() bool { return func() bool { return true }() }\nfunc (Claim) sealed() {}\nvar count int\nvar Check = func() {}\nvar ErrJoined = errors.Join(nil)\n',
          },
          "GO_PORT_SHAPE",
        ),
      ).toEqual([
        "Function Claim.Valid",
        "Function Claim.sealed",
        "Function Open",
        "Function literal in Claim.Valid",
        "Function literal in package scope",
        "Variable Check",
        "Variable ErrJoined",
        "Variable count",
      ]);
      expect(
        reportsOf(
          { [`${directory}/journal_test.go`]: "package repo\n" },
          "GO_PORT_SHAPE",
        ),
      ).toEqual([
        {
          code: "GO_PORT_SHAPE",
          file: `${directory}/journal_test.go`,
          detail: "Test file in a port package",
        },
      ]);
    }
  });

  it.each(["app/port", "app/port/browser", "app/ports", "app/ports/other"])(
    "admits no ports of a module in %s",
    (folder) => {
      const file = `apps/engine/modules/chat/${folder}/clock.go`;
      denied(
        check({ [file]: `package ${path.posix.basename(folder)}\n` }),
        "GO_UNCLASSIFIED",
        file,
      );
    },
  );

  it("GO_PORT_SHAPE reads every spec of a variable block", () => {
    expect(
      inChat(
        {
          [`${repo}/journal.go`]:
            'package repo\nimport e "errors"\nvar (\n\tErrBusy = e.New("busy")\n\tlimit = 8\n\tErrFirst, ErrSecond error = e.New(`first`), e.New(text)\n\tErrLong = e.New(\n\t\t"long",\n\t)\n\tbare error\n)\nvar known = e.New("busy") == ErrBusy\n',
        },
        "GO_PORT_SHAPE",
      ),
    ).toEqual([
      "Variable ErrSecond",
      "Variable bare",
      "Variable known",
      "Variable limit",
    ]);
  });

  it("GO_PORT_SHAPE allows passive declarations and ignores comments and strings", () => {
    expect(
      reportsOf(
        {
          [`${repo}/journal.go`]:
            'package repo\nimport "errors"\n// func Open() {}\n/* var count int */\nconst Text = "func Open() {}; var count int"\ntype Mode string\ntype Check func(string) error\ntype Claim struct {\n\tRun func() error\n}\ntype Journal interface {\n\tWalk(func(Claim) bool) error\n}\nvar ErrBusy = errors.New("busy")\n',
          [`${client}/journal.go`]: "package client\ntype Claim struct{}\n",
          "apps/engine/modules/chat/domain/turn/turn_test.go": "package turn\n",
          "apps/engine/kernel/app/pkg/peer/peer.go":
            "package peer\nfunc Open() {}\n",
        },
        "GO_PORT_SHAPE",
      ),
    ).toEqual([]);
  });

  it("GO_PORT_IMPORT allows a lower kind only", () => {
    const target = "apps/engine/modules/chat/app/ports/client";
    const files = (directory: string, imported: string) => ({
      [`${directory}/journal.go`]: `package repo\nimport _ "${prefix}${imported}"\n// import _ "${prefix}${target}"\n`,
      [`${imported}/clock.go`]: "package client\n",
    });
    const kinds = "apps/engine/modules/chat/app/ports";
    for (const [from, to] of [
      [repo, target],
      [`${kinds}/peer`, target],
      [target, `${kinds}/peer`],
      [target, `${kinds}/capability`],
    ] as [string, string][])
      expect(details(files(from, to), "GO_PORT_IMPORT")).toEqual([prefix + to]);
    for (const [from, to] of [
      [repo, turn],
      [target, repo],
      [`${kinds}/capability`, target],
      ["apps/engine/modules/chat/infra/repos/turn", target],
    ] as [string, string][])
      expect(reportsOf(files(from, to), "GO_PORT_IMPORT")).toEqual([]);
  });

  it("refuses a store folder under the ports, which is not a port kind", () => {
    const report = check({
      [["apps/engine/modules/chat/app/ports", "store", "clock.go"].join("/")]:
        "package store\n",
    }).report;
    expect(report.violations).not.toEqual([]);
  });

  it("GO_CAPABILITY_IMPORT covers services and infrastructure, not inbound adapters or boot", () => {
    const capability = "apps/engine/modules/chat/app/capabilities/consent";
    const files = (directory: string) => ({
      [`${directory}/policy.go`]: source(prefix + capability),
      [`${capability}/consent.go`]: "package consent\n",
    });
    for (const directory of [
      scenario,
      "apps/engine/modules/chat/infra/native/recovery",
    ])
      expect(details(files(directory), "GO_CAPABILITY_IMPORT")).toEqual([
        prefix + capability,
      ]);
    for (const directory of [
      "apps/engine/modules/chat/inbound/rpc/turn",
      "apps/engine/modules/chat/inbound/cli/turn",
      "apps/engine/modules/chat/inbound/peers/turn",
      "apps/engine/modules/chat/app/capabilities/archive",
      "apps/engine/boot",
    ])
      expect(reportsOf(files(directory), "GO_CAPABILITY_IMPORT")).toEqual([]);
    expect(
      reportsOf(
        {
          [`${scenario}/policy.go`]: `package start\n// import _ "${prefix}${capability}"\nconst path = "${prefix}${capability}"\n`,
        },
        "GO_CAPABILITY_IMPORT",
      ),
    ).toEqual([]);
  });

  it("GO_APP_FORMAT reports one row per file and kind", () => {
    expect(
      inChat(
        {
          [`${scenario}/start.go`]:
            'package start\nimport codec "encoding/json"\ntype A struct {\n\tX string `yaml:"x" json:"x"`\n\tY string `json:"y"`\n}\ntype B struct {\n\tInner struct {\n\t\tZ string "json:\\"z\\""\n\t}\n}\n',
        },
        "GO_APP_FORMAT",
      ),
    ).toEqual(["Imports encoding/json", "Struct tag with a json: key"]);
    expect(
      reportsOf(
        {
          [`${scenario}/start.go`]:
            'package start\n// import "encoding/json"\n// type A struct { X string `json:"x"` }\nconst tag = `json:"x"`\nconst text = "struct { encoding/json }"\ntype A struct {\n\tX string `yaml:"x"` // `json:"x"`\n\tY string `doc:"not json:y"`\n}\n',
          "apps/engine/modules/chat/domain/turn/turn.go":
            'package turn\nimport _ "encoding/json"\ntype A struct {\n\tX string `json:"x"`\n}\n',
          "apps/engine/modules/chat/infra/repos/turn/turn.go":
            'package turn\nimport _ "encoding/json"\n',
          [`${scenario}/start_test.go`]:
            'package start\nimport _ "encoding/json"\n',
        },
        "GO_APP_FORMAT",
      ),
    ).toEqual([]);
  });

  const policy = (body: string) => ({
    [`${turn}/policy.go`]: `package turn\nfunc Valid(err error) {\n${body}\n}\n`,
  });

  it.each([
    ['if err.Error() == "a" {}', ['err.Error() == "a" in Valid']],
    ['if "a" != f.cause.Error() {}', ['f.cause.Error() != "a" in Valid']],
    ["_ = load().Error() == code", ["load().Error() == in Valid"]],
    ['_ = err.Error() < "a"', ['err.Error() < "a" in Valid']],
    ['_ = "a" >= err.Error()', ['err.Error() >= "a" in Valid']],
    ['_ = "a" > err.Error()', ['err.Error() > "a" in Valid']],
    ["_ = errs[0].Error() != code", ["errs[0].Error() != in Valid"]],
    [
      "_ = err.(*Failure).Error() == code",
      ["err.(*Failure).Error() == in Valid"],
    ],
    ["switch err.Error() {\n}", ["switch err.Error() in Valid"]],
    ["switch prepare(); err.Error() {\n}", ["switch err.Error() in Valid"]],
    [
      'if text := err.Error(); text == "a" || text == "b" {}',
      ['err.Error() == "a" in Valid', 'err.Error() == "b" in Valid'],
    ],
    [
      'if ok, text := true, err.Error(); ok {\n} else if text != "a" {}',
      ['err.Error() != "a" in Valid'],
    ],
    [
      'switch text := err.Error(); text {\ncase "a":\n}',
      ["switch err.Error() in Valid"],
    ],
    [
      'switch text := err.Error(); {\ncase text == "a":\n}',
      ['err.Error() == "a" in Valid'],
    ],
    [
      'if err.Error() == "a" {}\nif err.Error() == "a" {}',
      ['err.Error() == "a" in Valid', 'err.Error() == "a" in Valid #2'],
    ],
  ])("GO_ERROR_TEXT reports %s", (body, expected) => {
    expect(details(policy(body), "GO_ERROR_TEXT").sort()).toEqual(
      [...expected].sort(),
    );
  });

  it.each([
    "if errors.Is(err, errBusy) {}",
    "text := err.Error()\nlog(text)",
    "if text := err.Error(); len(text) > 1 {}",
    'if text := err.Error(); ready(text) {}\nif text == "a" {}',
    'if strings.Contains(err.Error(), "a") == true {}',
    "switch classify(err.Error()) {\n}",
    "code = err.Error()",
    "texts <- err.Error()",
    '// if err.Error() == "a" {}\n_ = "err.Error() == code; switch err.Error() {"',
    "_ = `if m := err.Error(); m == code {}`",
  ])("GO_ERROR_TEXT allows %s", (body) => {
    expect(reportsOf(policy(body), "GO_ERROR_TEXT")).toEqual([]);
  });

  it("GO_ERROR_INLINE identifies each call by literal or enclosing function", () => {
    expect(
      inChat(
        {
          [`${turn}/policy.go`]:
            'package turn\nimport e "errors"\nfunc (p *Policy) Check(text string) error {\n\tif text == "" {\n\t\treturn e.New("empty")\n\t}\n\tif text == "a" {\n\t\treturn e.New("empty")\n\t}\n\treturn e.New(text)\n}\nvar build = func() error { return e.New(`literal`) }\nfunc Join() error { return e.New("a" + "b") }\n',
        },
        "GO_ERROR_INLINE",
      ),
    ).toEqual([
      "errors.New in Join",
      "errors.New in Policy.Check",
      'errors.New("empty")',
      'errors.New("empty") #2',
      "errors.New(`literal`)",
    ]);
  });

  it("GO_ERROR_INLINE sees a call through a dot import", () => {
    expect(
      inChat(
        {
          "apps/engine/modules/chat/infra/repos/turn/turn.go":
            'package turn\nimport . "errors"\nvar ErrBusy = New("busy")\nfunc Open() error { return New("lost") }\nfunc Read(r Reader) error { return r.New("other") }\n',
        },
        "GO_ERROR_INLINE",
      ),
    ).toEqual(['errors.New("lost")']);
  });

  it("GO_ERROR_INLINE allows package-level errors, tests, comments and strings", () => {
    expect(
      reportsOf(
        {
          "apps/engine/modules/chat/domain/errors.go":
            'package domain\nimport "errors"\nvar ErrBusy = errors.New("busy")\nvar (\n\tErrDone = errors.New("done")\n)\nfunc Valid() string {\n\t// return errors.New("x")\n\treturn "errors.New(\\"x\\")"\n}\n',
          [`${turn}/policy_test.go`]:
            'package turn\nimport "errors"\nfunc f() error { return errors.New("x") }\n',
          "pkg/ipc/frame.go":
            'package ipc\nimport "errors"\nfunc f() error { return errors.New("x") }\n',
        },
        "GO_ERROR_INLINE",
      ),
    ).toEqual([]);
  });

  // One contract package beside the application, domain and kernel packages it
  // may import; the findings are the import paths GO_CONTRACT_SERVICE reports.
  const published = "apps/engine/modules/chat/inbound/peers/turn";
  const consent = "apps/engine/modules/chat/app/capabilities/consent";
  const identity = "apps/engine/kernel/domain/identity";
  const contractFindings = (imported: string, body: string) =>
    details(
      {
        [`${published}/server.go`]: `package turn\nimport "${prefix}${imported}"\n${body}\n`,
        [`${service}/create.go`]:
          'package turn\ntype Service struct{}\ntype Handle struct{}\ntype Command struct{}\ntype Result struct{ Handle *Handle }\nfunc (h *Handle) Current() bool { return true }\nconst Busy Code = "busy"\ntype Code string\ntype Refused struct{}\nfunc (r Refused) Error() string { return "" }\n',
        [`${consent}/reader.go`]:
          "package consent\ntype Reader struct{}\nfunc NewReader() *Reader { return nil }\ntype Policy struct{}\nfunc (Policy) Select() {}\ntype Gate struct{}\nfunc Open() *Gate { return nil }\n",
        [`${client}/policy.go`]: "package client\ntype Clock struct{}\n",
        [`${repo}/journal.go`]: "package repo\ntype Key struct{}\n",
        [`${turn}/policy.go`]: "package turn\ntype Turn struct{}\n",
        [`${identity}/policy.go`]: "package identity\ntype ID string\n",
        "apps/engine/modules/chat/inbound/peers/start/server.go":
          "package start\ntype Request struct{}\n",
      },
      "GO_CONTRACT_SERVICE",
    );

  it.each([
    ["a field", service, "type Contract struct{ service *turn.Service }"],
    ["a parameter", service, "func wrap(service *turn.Service) {}"],
    [
      "a capability no function builds",
      consent,
      "type Contract struct{ policy consent.Policy }",
    ],
    [
      "a capability from another constructor",
      consent,
      "type Contract struct{ gate *consent.Gate }",
    ],
    [
      "a capability variable",
      consent,
      "func wrap() { var held *consent.Reader; _ = held }",
    ],
  ])(
    "GO_CONTRACT_SERVICE refuses a concrete service or capability as %s",
    (_name, imported, body) => {
      expect(contractFindings(imported, body)).toEqual([prefix + imported]);
    },
  );

  it.each([
    [
      "a private interface over commands and results",
      service,
      "type runner interface{ Run(turn.Command) (*turn.Result, error) }\ntype Server struct{ service runner }\nfunc New(service runner) *Server { return nil }",
    ],
    [
      "the typed-nil comparison",
      service,
      "type runner interface{ Run() }\nfunc New(service runner) { if service == (*turn.Service)(nil) {} }",
    ],
    [
      "a handle no constructor builds",
      service,
      "type Server struct{ handle *turn.Handle }",
    ],
    [
      "an error",
      service,
      "func code(err turn.Refused) string { return err.Error() }",
    ],
    [
      "a converted constant",
      service,
      "const Busy = string(turn.Busy)\nvar Wait, Limit = 1, len(turn.Busy)",
    ],
    ["a bare import", service, ""],
  ])("GO_CONTRACT_SERVICE allows %s", (_name, imported, body) => {
    expect(contractFindings(imported, body)).toEqual([]);
  });

  it.each([
    ["a parameter", client, "func New(now client.Clock) {}"],
    [
      "a method result",
      service,
      "type Contract struct{}\nfunc (c *Contract) Read() (turn.Result, error) { return turn.Result{}, nil }",
    ],
    ["a field", repo, "type Response struct{ Key repo.Key }"],
    [
      "a nested field",
      turn,
      "type Response struct{ Items []item }\ntype item struct{ Turn turn.Turn }",
    ],
    ["an embedded field", service, "type Response struct{ turn.Result }"],
    ["an alias", repo, "type Key = repo.Key"],
    [
      "an interface method",
      service,
      "type Reader interface{ Read() turn.Result }",
    ],
    ["a variable", repo, "var Default *repo.Key"],
    ["an inferred variable", repo, "var Default = repo.Key{}"],
    ["an inferred pointer", repo, "var Default = &repo.Key{}"],
    ["an inferred slice", repo, "var Defaults = []repo.Key{}"],
    [
      "an inferred second value",
      repo,
      "var Size, Default = f(1, 2), repo.Key{}",
    ],
    ["an inferred constant", service, "const Busy = turn.Busy"],
    [
      "an embedded generic field",
      service,
      "type box[T any] struct{ Value T }\ntype Response struct{ box[turn.Result] }",
    ],
  ])(
    "GO_CONTRACT_SERVICE refuses an internal type published as %s",
    (_name, imported, body) => {
      expect(contractFindings(imported, body)).toEqual([prefix + imported]);
    },
  );

  it.each([
    [
      "kernel domain values",
      identity,
      "type Response struct{ ID identity.ID }\nfunc Read(id identity.ID) {}",
    ],
    [
      "a sibling contract type",
      "apps/engine/modules/chat/inbound/peers/start",
      "type Response struct{ Request start.Request }",
    ],
    [
      "internal types behind unexported names",
      repo,
      "type Response struct{ key repo.Key }\nfunc from(key repo.Key) Response { return Response{key: key} }\ntype held struct{ Key repo.Key }",
    ],
    [
      "a comment and a string",
      repo,
      '// type Key = repo.Key\nconst Path = "repo.Key"',
    ],
  ])("GO_CONTRACT_SERVICE allows %s", (_name, imported, body) => {
    expect(contractFindings(imported, body)).toEqual([]);
  });

  // One service package beside the ports and the domain it may import.
  const ports = "apps/engine/modules/chat/app/ports";
  const refused = (root: string, value: string) =>
    `${root} publishes ${value}: keep facts in domain and live objects in the constructor`;
  const valueFindings = (body: string, rest = "", imported: string = repo) =>
    inChat(
      {
        [`${scenario}/start.go`]: `package start\nimport "${prefix}${imported}"\n${body}\n`,
        [`${scenario}/policy.go`]: `package start\n${rest}\n`,
        [`${repo}/journal.go`]: "package repo\ntype Claim struct{}\n",
        [`${turn}/policy.go`]: "package turn\ntype Turn struct{}\n",
      },
      "GO_PORT_VALUE",
    );

  it.each([
    ["a direct field", "type StartResult struct{ Claim repo.Claim }"],
    [
      "a nested type of the package",
      "type StartResult struct{ Items []item }\ntype item struct{ held }\ntype held struct{ Claim repo.Claim }",
    ],
    ["an embedded field", "type StartResult struct{ repo.Claim }"],
    ["an embedded pointer", "type StartResult struct{ *repo.Claim }"],
    ["a pointer", "type StartResult struct{ Claim *repo.Claim }"],
    ["a slice", "type StartResult struct{ Claims []repo.Claim }"],
    ["a map", "type StartResult struct{ Claims map[string]repo.Claim }"],
    [
      "an anonymous struct",
      "type StartResult struct{ Inner struct{ Claim repo.Claim } }",
    ],
    [
      "a generic field",
      "type box[T any] struct{ Value T }\ntype StartResult struct{ Claim box[repo.Claim] }",
    ],
    [
      "a method",
      "type StartResult struct{}\nfunc (r *StartResult) Claim() repo.Claim { return repo.Claim{} }",
    ],
    ["another name for a port type", "type StartResult = repo.Claim"],
    ["another name for a pointer", "type StartResult = *repo.Claim"],
    ["a list", "type StartResult []repo.Claim"],
    ["a table", "type StartResult map[string]*repo.Claim"],
    ["a channel", "type StartResult chan repo.Claim"],
    [
      "another name for a type of the package",
      "type claim struct{ Claim repo.Claim }\ntype StartResult claim",
    ],
  ])("GO_PORT_VALUE refuses %s", (_name, body) => {
    expect(valueFindings(body)).toEqual([refused("StartResult", "repo.Claim")]);
  });

  it.each([
    ["type StartResult struct{ Run func(repo.Claim) }", "func at Run"],
    ["type StartResult struct{ Run func() repo.Claim }", "func at Run"],
    ["type StartResult func(repo.Claim) error", "func"],
  ])("GO_PORT_VALUE reports the callback and its port in %s", (body, value) => {
    expect(valueFindings(body)).toEqual([
      refused("StartResult", value),
      refused("StartResult", "repo.Claim"),
    ]);
  });

  it.each([
    ["Command", "Run func(error)", "", "Run"],
    ["Query", "Next retry", "type retry func(error)", "Next"],
    [
      "Result",
      "Items []item",
      "type item struct{ Child struct{ Run func(error) } }",
      "Items.Child.Run",
    ],
    [
      "Command",
      "entry",
      "type entry struct{ Retry retry }; type retry = func(error)",
      "Retry",
    ],
  ])(
    "GO_PORT_VALUE follows functions without imports in a %s with %s",
    (suffix, field, rest, path) => {
      expect(
        inChat(
          {
            [`${scenario}/start.go`]: `package start\ntype Start${suffix} struct{ ${field} }\n`,
            [`${scenario}/policy.go`]: `package start\n${rest}\n`,
          },
          "GO_PORT_VALUE",
        ),
      ).toEqual([refused(`Start${suffix}`, `func at ${path}`)]);
    },
  );

  it.each([
    "type StartCommand struct{ run func(error) }",
    "type StartQuery struct{ Item item }; type item struct{ retry func(error) }",
    "type StartResult struct{ Count int; Next *StartResult }",
  ])(
    "GO_PORT_VALUE allows private callbacks and plain values in %s",
    (body) => {
      expect(valueFindings(body)).toEqual([]);
    },
  );

  it("GO_PORT_VALUE names each public field of a named function type", () => {
    expect(
      valueFindings(
        "type StartCommand struct{ First, Second retry; hidden retry }",
        "type retry func(error)",
      ),
    ).toEqual([
      refused("StartCommand", "func at First"),
      refused("StartCommand", "func at Second"),
    ]);
  });

  it("GO_PORT_VALUE names each embedded function type", () => {
    expect(
      valueFindings(
        "type StartCommand struct{ First; Second }\ntype First func(repo.Claim)\ntype Second = First",
      ),
    ).toEqual([
      refused("StartCommand", "func at First"),
      refused("StartCommand", "func at Second"),
      refused("StartCommand", "repo.Claim"),
    ]);
  });

  it("GO_PORT_VALUE reports each root once for each port type", () => {
    expect(
      valueFindings(
        "type StartCommand struct{ A, B repo.Claim; C []repo.Claim }\ntype Query struct{ held }\ntype Result struct{ held }",
        `import "${prefix}${repo}"\ntype held struct{ Claim repo.Claim; Other repo.Key }`,
      ),
    ).toEqual([
      refused("Query", "repo.Claim"),
      refused("Query", "repo.Key"),
      refused("Result", "repo.Claim"),
      refused("Result", "repo.Key"),
      refused("StartCommand", "repo.Claim"),
    ]);
  });

  it("GO_PORT_VALUE names the file of the root and reads an alias import", () => {
    expect(
      reportsOf(
        {
          [`${scenario}/start.go`]:
            "package start\ntype StartResult struct{ Item held }\n",
          [`${scenario}/policy.go`]: `package start\nimport kept "${prefix}${repo}"\ntype held struct{ Claim kept.Claim }\n`,
          [`${repo}/journal.go`]: "package repo\ntype Claim struct{}\n",
        },
        "GO_PORT_VALUE",
      ),
    ).toEqual([
      {
        code: "GO_PORT_VALUE",
        file: `${scenario}/start.go`,
        detail: refused("StartResult", "repo.Claim"),
      },
    ]);
  });

  it.each([
    `${ports}/repo`,
    `${ports}/peer`,
    `${ports}/client`,
    `${ports}/capability`,
  ])("GO_PORT_VALUE counts %s as a port", (imported) => {
    const name = path.posix.basename(imported);
    const module = imported.split("/")[3]!;
    const start = `apps/engine/modules/${module}/app/services/start/start.go`;
    expect(
      details(
        {
          [start]: `package start\nimport "${prefix}${imported}"\ntype StartQuery struct{ Value ${name}.Value }\n`,
          [`${imported}/value.go`]: `package ${name}\ntype Value struct{}\n`,
        },
        "GO_PORT_VALUE",
      ),
    ).toEqual([refused("StartQuery", `${name}.Value`)]);
  });

  it.each([
    ["a domain type", "type StartResult struct{ Turn turn.Turn }", turn],
    [
      "a port given to the constructor",
      "type Deps struct{ Claim repo.Claim }\ntype Service struct{ claim repo.Claim }\nfunc New(Deps) *Service { return nil }",
      repo,
    ],
    [
      "another exported type",
      "type Snapshot struct{ Claim repo.Claim }\ntype ResultSet struct{ Claim repo.Claim }",
      repo,
    ],
    ["an unexported root", "type startResult struct{ Claim repo.Claim }", repo],
    [
      "an unexported field",
      "type StartResult struct{ claim repo.Claim; held held }\ntype held struct{ Claim repo.Claim }",
      repo,
    ],
    [
      "an interface named as a result",
      "type StartResult interface{ Claim() repo.Claim }",
      repo,
    ],
    [
      "a comment and a string",
      'type StartResult struct{ Text string `is:"repo.Claim"` } // repo.Claim',
      repo,
    ],
  ])("GO_PORT_VALUE allows %s", (_name, body, imported) => {
    expect(valueFindings(body, "", imported)).toEqual([]);
  });

  it("GO_PORT_VALUE reads the production files of services only", () => {
    const body = `package start\nimport "${prefix}${repo}"\ntype StartResult struct{ Claim repo.Claim }\n`;
    expect(
      reportsOf(
        {
          [`${scenario}/start_test.go`]: body,
          "apps/engine/modules/chat/app/capabilities/start/start.go": body,
          "apps/engine/modules/chat/inbound/rpc/start/start.go": body,
          [`${repo}/journal.go`]: "package repo\ntype Claim struct{}\n",
        },
        "GO_PORT_VALUE",
      ),
    ).toEqual([]);
  });

  // One adapter package beside the application and the domain it may import.
  const answers = (root: string, value: string) =>
    `${root} answers ${value}: an adapter gives out only its own responses`;
  const answerFindings = (body: string, layer = "rpc", imported = turn) =>
    inChat(
      {
        [`apps/engine/modules/chat/inbound/${layer}/start/server.go`]: `package start\nimport "${prefix}${imported}"\n${body}\n`,
        [`${turn}/policy.go`]: "package turn\ntype Turn struct{}\n",
        [`${scenario}/start.go`]: "package start\ntype Service struct{}\n",
      },
      "GO_INBOUND_VALUE",
    );

  it.each([
    ["a result", "Read", "func Read() turn.Turn { return turn.Turn{} }"],
    [
      "a pointer beside an error",
      "Read",
      "func Read() (*turn.Turn, error) { return nil, nil }",
    ],
    [
      "a named result",
      "Read",
      "func Read() (held turn.Turn, err error) { return }",
    ],
    [
      "a func that answers it",
      "Read",
      "func Read() func() turn.Turn { return nil }",
    ],
    [
      "a list that answers it",
      "Read",
      "func Read() (held [2]turn.Turn, _ map[string]int) { return }",
    ],
    [
      "a field of what it answers",
      "Read",
      "type Reply struct{ Turn turn.Turn }\nfunc Read() Reply { return Reply{} }",
    ],
    [
      "a named result whose type holds it",
      "Read",
      "type held struct{ Turn turn.Turn }\nfunc Read() (count held) { return }",
    ],
    [
      "a method of a private type it answers",
      "New",
      "type server struct{}\nfunc (*server) Turn() turn.Turn { return turn.Turn{} }\nfunc New() *server { return nil }",
    ],
    [
      "a method of a type nobody constructs",
      "Reader.Read",
      "type Reader struct{}\nfunc (Reader) Read() turn.Turn { return turn.Turn{} }",
    ],
    [
      "a pointer method of a type nobody constructs",
      "Reader.Read",
      "type Reader struct{}\nfunc (*Reader) Read() turn.Turn { return turn.Turn{} }",
    ],
    [
      "a method that a type embeds",
      "Reader",
      "type reader struct{}\nfunc (reader) Read() turn.Turn { return turn.Turn{} }\ntype Reader struct{ reader }",
    ],
    ["a type that embeds it", "Reader", "type Reader struct{ *turn.Turn }"],
    ["another name of it", "Turn", "type Turn = turn.Turn"],
    [
      "a variable",
      "Read",
      "var Read = func() turn.Turn { return turn.Turn{} }",
    ],
  ])("GO_INBOUND_VALUE refuses %s", (_name, root, body) => {
    expect(answerFindings(body)).toEqual([answers(root, "turn.Turn")]);
    expect(answerFindings(body, "cli")).toEqual([answers(root, "turn.Turn")]);
  });

  it.each([
    [
      "what a constructor is given and keeps",
      "type Server struct{ held turn.Turn }\nfunc New(held turn.Turn) *Server { return &Server{held} }",
    ],
    [
      "what a method is given",
      "type Server struct{}\nfunc (*Server) Take(held turn.Turn) error { return nil }",
    ],
    ["an unexported function", "func read() turn.Turn { return turn.Turn{} }"],
    [
      "an interface of the consumer",
      "type Owner interface{ Turn() turn.Turn }\ntype Server struct{ owner Owner }\nfunc New(owner Owner) *Server { return &Server{owner} }",
    ],
    [
      "a result that has the name of a type",
      "type held struct{ Turn turn.Turn }\nfunc Count() (held int) { return 0 }\nfunc Each() func(held, other int) (held int) { return nil }",
    ],
  ])("GO_INBOUND_VALUE allows %s", (_name, body) => {
    expect(answerFindings(body)).toEqual([]);
  });

  it("GO_INBOUND_VALUE counts a service of the application too", () => {
    expect(
      answerFindings(
        "func Owner() *start.Service { return nil }",
        "rpc",
        scenario,
      ),
    ).toEqual([answers("Owner", "start.Service")]);
  });

  it("GO_INBOUND_VALUE finds a second export of a type beside the first", () => {
    const held =
      "type held struct{ Turn turn.Turn }\nfunc Read() held { return held{} }";
    expect(
      answerFindings(`${held}\nfunc Again() held { return held{} }`),
    ).toEqual([answers("Again", "turn.Turn"), answers("Read", "turn.Turn")]);
  });

  describe("GO_UNREACHED_PACKAGE", () => {
    const command = {
      "apps/engine/cmd/farol/main.go": `package main\nimport _ "${prefix}apps/engine/boot"\nfunc main() {}\n`,
    };
    const boot = (name: string, target: string, tag = "") => ({
      [`apps/engine/boot/${name}`]: `${tag && `//go:build ${tag}\n\n`}package boot\nimport _ "${prefix}${target}"\n`,
    });
    const kit = (name: string) => ({
      [`pkg/${name}/${name}.go`]: `package ${name}\n`,
    });
    const unreached = (files: Record<string, string>) =>
      check({ ...command, ...files }).report.violations.filter(({ code }) =>
        code.startsWith("GO_UNREACHED_"),
      );

    it.each([
      ["any platform", "app.go", ""],
      ["darwin only, by file name", "boot_darwin.go", ""],
      ["linux only, by build tag", "app.go", "linux && gc || linux"],
      ["the packaged build, which has no cgo", "app.go", "!cgo"],
      ["the oldest level of a processor", "app.go", "arm64.v8.0 || amd64.v1"],
      ["the release of go.mod", "app.go", "go1.27 && !go1.28"],
    ])("allows a package that a command imports on %s", (_name, file, tag) => {
      expect(
        unreached({ ...boot(file, "pkg/clock", tag), ...kit("clock") }),
      ).toEqual([]);
    });

    it("takes a directive from the header alone, and none from a block comment", () => {
      const file = (head: string) => ({
        "apps/engine/boot/app.go": `${head}package boot\nimport _ "${prefix}pkg/clock"\n`,
        ...kit("clock"),
      });
      for (const head of [
        "/*\n//go:build windows\n*/\n",
        "/*\npackage old\n*/\n//go:build linux\n\n",
        "// Not a directive: //go:build windows\n\n",
      ])
        expect(unreached(file(head)), head).toEqual([]);
      expect(
        unreached(file("/* A note. */\n\n//go:build windows\n\n")).map(
          (found) => found.file,
        ),
      ).toContain("pkg/clock");
    });

    it.each([
      ["nothing imports", {}],
      ["only a build with cgo imports", boot("cgo.go", "pkg/clock", "cgo")],
      [
        "only a later toolchain or processor imports",
        boot("later.go", "pkg/clock", "go1.28 || arm64.v9.0 || amd64.v3"),
      ],
      ["only a test imports", { "apps/engine/boot/boot_test.go": source() }],
      [
        "only a build for another system imports",
        boot("other.go", "pkg/clock", "!darwin && !linux"),
      ],
      [
        "only a build with a custom tag imports",
        boot("native.go", "pkg/clock", "darwin && farol_native_process"),
      ],
      [
        "only another unreached package imports",
        {
          "pkg/lock/lock.go": `package lock\nimport _ "${prefix}pkg/clock"\n`,
        },
      ],
    ])("refuses a package that %s", (_name, files) => {
      const found = unreached({
        ...boot("app.go", "pkg/trace"),
        ...kit("trace"),
        ...kit("clock"),
        ...files,
      });
      expect(found).toContainEqual(
        expect.objectContaining({
          code: "GO_UNREACHED_PACKAGE",
          file: "pkg/clock",
        }),
      );
      expect(found.map(({ file }) => file)).not.toContain("pkg/trace");
    });

    it("refuses a module package too, and an exception a command has outgrown", () => {
      const turnDomain = "apps/engine/modules/chat/domain/turn";
      expect(
        unreached({
          ...boot("app.go", "pkg/fake"),
          ...kit("fake"),
          [`${turnDomain}/turn.go`]: "package turn\n",
        }).map(({ code, file }) => [code, file]),
      ).toEqual([
        ["GO_UNREACHED_PACKAGE", turnDomain],
        ["GO_UNREACHED_EXCEPTION", "pkg/fake"],
      ]);
      expect(
        unreached({
          ...boot("app.go", "pkg/clock"),
          ...kit("clock"),
          ...kit("fake"),
        }),
      ).toEqual([]);
    });
  });

  it("GO_CONTRACT_SERVICE reads contracts only", () => {
    expect(
      reportsOf(
        {
          "apps/engine/modules/chat/inbound/rpc/turn/adapter.go": `package turn\nimport "${prefix}${service}"\ntype Adapter struct{ Service *turn.Service }\n`,
          [`${service}/create.go`]: "package turn\ntype Service struct{}\n",
        },
        "GO_CONTRACT_SERVICE",
      ),
    ).toEqual([]);
  });
});

describe("GO_INFRA_SHAPE: the folders of a module's infra", () => {
  const scoped = enforcement({ migrated: migrate("GO_INFRA_SHAPE", "chat") });
  const infra = "apps/engine/modules/chat/infra";
  it.each([
    ["a file directly in infra", infra],
    ["a folder of a mechanism", `${infra}/gate`],
    ["a file directly in clients", `${infra}/clients`],
    ["a file directly in peers", `${infra}/peers`],
    ["a file directly in repos", `${infra}/repos`],
    ["a folder two levels below clients", `${infra}/clients/browser/frame`],
    ["files directly in internal", `${infra}/clients/browser/internal`],
    ["a folder below a helper", `${infra}/repos/session/internal/codec/part`],
    ["a helper below a peer", `${infra}/peers/computer/internal/codec`],
  ])("refuses %s", (_name, directory) => {
    const file = `${directory}/policy.go`;
    denied(
      check({ [file]: source(), [enforcementFile]: scoped }),
      "GO_INFRA_SHAPE",
      directory,
    );
  });
  it("refuses a folder that holds no Go file", () => {
    const directory = `${infra}/gate`;
    denied(
      check({ [`${directory}/policy.json`]: "{}", [enforcementFile]: scoped }),
      "GO_INFRA_SHAPE",
      directory,
    );
  });
  it("admits what an adapter reads below its own folder", () => {
    const result = check({
      [`${infra}/clients/browser/frame.go`]: source(),
      [`${infra}/clients/browser/testdata/old/frame.json`]: "{}",
      [enforcementFile]: scoped,
    });
    expect(
      result.report.report.findings.filter(
        ({ code }) => code === "GO_INFRA_SHAPE",
      ),
    ).toEqual([]);
  });
  it("refuses a folder that holds only a test", () => {
    const directory = `${infra}/gate`;
    denied(
      check({
        [`${directory}/policy_test.go`]: source(),
        [enforcementFile]: scoped,
      }),
      "GO_INFRA_SHAPE",
      directory,
    );
  });
  it.each([
    `${infra}/clients/browser`,
    `${infra}/peers/computer`,
    `${infra}/repos/session`,
    `${infra}/repos/session/internal/document`,
    `${infra}/clients/browser/internal/frame`,
    "apps/engine/modules/computer/infra/clients/process",
  ])("admits %s", (directory) => {
    const result = check({
      [`${directory}/policy.go`]: source(),
      [enforcementFile]: scoped,
    });
    expect(
      result.report.report.findings.filter(
        ({ code }) => code === "GO_INFRA_SHAPE",
      ),
    ).toEqual([]);
    expect(
      result.report.violations.filter(({ code }) => code === "GO_INFRA_SHAPE"),
    ).toEqual([]);
  });
});

describe("ADR-0002 names of imported packages", () => {
  const module = "apps/engine/modules/";
  const user = "apps/engine/boot/user.go";
  const at = (inside: string) => `${prefix}${module}${inside}`;
  // Each import is written as in Go, the path relative to the modules or, with
  // a leading slash, outside them.
  const importing = (...lines: [string, string?][]) =>
    `package boot\n\nimport (\n${lines
      .map(([inside, alias]) => {
        const specifier = inside.startsWith("/") ? inside.slice(1) : at(inside);
        return `\t${alias ? `${alias} ` : ""}"${specifier}"\n`;
      })
      .join("")})\n`;
  const listed = (
    code: string,
    files: Record<string, string>,
    enforced?: string,
  ) => {
    const result = run(
      {
        ...files,
        ...(enforced ? { [enforcementFile]: enforced } : {}),
      },
      ["--json", "--rule", code],
    );
    expect(result.stderr).toBe("");
    const report = JSON.parse(result.stdout) as Report & {
      report: { listed: Scoped[] };
    };
    return {
      violations: report.violations.filter((item) => item.code === code),
      details: report.report.listed.map(({ detail }) =>
        detail.replaceAll(`${prefix}${module}`, ""),
      ),
    };
  };
  const names = (...lines: [string, string?][]) =>
    listed("GO_IMPORT_NAME", { [user]: importing(...lines) }).details;
  const wanted = (inside: string, found: string, want: string) =>
    `imports ${inside} as ${found}; its name is ${want}`;

  it.each([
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
  ])("requires the role of %s even for a single import", (folder, role) => {
    const path = `task/${folder}/turn`;
    const name = `turn${role}`;
    expect(names([path, name])).toEqual([]);
    expect(names([path])).toEqual([wanted(path, "turn", name)]);
    const suffixed = `task/${folder}/${name}`;
    expect(names([suffixed])).toEqual([]);
    expect(names([suffixed, name + role])).toEqual([
      wanted(suffixed, name + role, name),
    ]);
  });

  it.each<[string, [string, string?][]]>([
    ["a plain domain name", [["task/domain/turn"]]],
    [
      "a service beside its domain and repository",
      [
        ["task/domain/handoff"],
        ["task/app/services/handoff", "handoffsvc"],
        ["task/infra/repos/handoff", "handoffrepo"],
      ],
    ],
    [
      "two domains, the module's own plain",
      [["task/domain/task"], ["chat/domain/task", "chattask"]],
    ],
    [
      "two ports with the same name and a third with a different name",
      [
        ["task/app/ports/repo", "taskrepoport"],
        ["task/app/ports/client", "clientport"],
        ["chat/app/ports/repo", "chatrepoport"],
      ],
    ],
    [
      "a domain beside a port with the same name",
      [["task/domain/repoport"], ["chat/app/ports/repo", "chatrepoport"]],
    ],
    [
      "an outside package beside a port",
      [["/context"], ["task/app/ports/context", "contextport"]],
    ],
    [
      "an outside alias beside a service",
      [
        ["/errors", "stderrors"],
        ["task/app/services/errors", "errorssvc"],
      ],
    ],
    [
      "nested packages that yield to the domain and an outside package",
      [
        ["computer/inbound/rpc/a/journal", "computerjournal"],
        ["computer/inbound/rpc/b/root", "computerroot"],
        ["/os/root"],
        ["computer/domain/journal"],
      ],
    ],
    ["a blank import", [["task/domain/task", "_"]]],
  ])("admits %s", (_name, lines) => {
    expect(names(...lines)).toEqual([]);
  });

  it("asks to split a file whose prefixed names still collide", () => {
    const twice = (path: string, found: string) =>
      expect.stringMatching(
        new RegExp(`${path} as ${found}; .* taskrepoport too: split the file$`),
      );
    expect(
      names(
        ["task/app/ports/repo", "storage"],
        ["chat/app/ports/repo", "chatrepoport"],
        ["task/domain/taskrepoport"],
      ),
    ).toEqual([
      twice("task/app/ports/repo", "storage"),
      twice("task/domain/taskrepoport", "taskrepoport"),
    ]);
  });

  it("requires a module prefix on both sides of a role collision", () => {
    expect(
      names(
        ["task/app/ports/repo", "repoport"],
        ["chat/app/ports/repo", "chatport"],
      ),
    ).toEqual([
      wanted("chat/app/ports/repo", "chatport", "chatrepoport"),
      wanted("task/app/ports/repo", "repoport", "taskrepoport"),
    ]);
  });

  it("keeps the domain name and prefixes the other package", () => {
    expect(
      names(["task/domain/task", "tasktask"], ["chat/domain/task"]),
    ).toEqual([
      wanted("chat/domain/task", "task", "chattask"),
      wanted("task/domain/task", "tasktask", "task"),
    ]);
    expect(
      names(["task/domain/repoport"], ["chat/app/ports/repo", "repoport"]),
    ).toEqual([wanted("chat/app/ports/repo", "repoport", "chatrepoport")]);
  });

  it("yields to an outside name even when it is an alias", () => {
    expect(
      names(
        ["/context", "turnsvc"],
        ["task/app/services/turn", "turnsvc"],
        ["/os/root"],
        ["computer/inbound/rpc/b/root"],
      ),
    ).toEqual([
      wanted("computer/inbound/rpc/b/root", "root", "computerroot"),
      wanted("task/app/services/turn", "turnsvc", "taskturnsvc"),
    ]);
  });

  it("refuses a needless alias and a wrong suffix", () => {
    expect(
      names(
        ["task/domain/turn", "turndomain"],
        ["task/domain/slot", "slot"],
        ["task/app/ports/repo", "taskport"],
      ),
    ).toEqual([
      wanted("task/app/ports/repo", "taskport", "repoport"),
      "imports task/domain/slot with the alias slot; its name is slot without an alias",
      wanted("task/domain/turn", "turndomain", "turn"),
    ]);
  });

  it("reads the package clause and tests, but no testdata", () => {
    const files = {
      [`${module}task/domain/turn/turn.go`]: "package other\n",
      "tests/integration/a_test.go": importing(["task/domain/turn", "x"]),
      "tests/integration/testdata/b.go": importing(["task/domain/turn", "x"]),
      "tests/integration/c.go.txt": importing(["task/domain/turn", "x"]),
    };
    expect(listed("GO_IMPORT_NAME", files).details).toEqual([
      wanted("task/domain/turn", "x", "turn"),
    ]);
  });

  it("only counts until a scope is migrated, then blocks", () => {
    const files = {
      [user]: importing(["task/app/services/turn", "x"]),
      [`${module}task/app/services/turn/turn.go`]: "package turn\n",
    };
    const plainRun = run(files, []);
    expect(plainRun.status).toBe(0);
    expect(plainRun.stdout).not.toContain("REPORT GO_IMPORT_NAME");
    expect(plainRun.stdout).toMatch(/^GO_IMPORT_NAME +1 .* 1$/mu);
    expect(run(files, ["--rule", "GO_IMPORT_NAME"]).stdout).toContain(
      `REPORT GO_IMPORT_NAME ${user}: imports ${at("task/app/services/turn")} as x; its name is turnsvc`,
    );
    const empty = enforcement({
      migrated: migrate("GO_IMPORT_NAME"),
      baseline: [],
    });
    expect(listed("GO_IMPORT_NAME", files, empty).violations).toEqual([]);
    const blocking = enforcement({
      migrated: migrate("GO_IMPORT_NAME", "boot"),
      baseline: [],
    });
    expect(listed("GO_IMPORT_NAME", files, blocking).violations).toHaveLength(
      1,
    );
  });

  it("judges every name of a package that is imported more than once", () => {
    const turn = "task/domain/turn";
    const wrong = [wanted(turn, "x", "turn")];
    expect(names([turn, "x"], [turn, "_"])).toEqual(wrong);
    expect(names([turn, "_"], [turn, "x"])).toEqual(wrong);
    expect(names([turn, "x"], [turn])).toEqual(wrong);
    expect(names([turn], [turn, "x"])).toEqual(wrong);
    expect(names([turn], [turn, "_"])).toEqual([]);
    expect(
      listed("GO_IMPORT_HIDDEN", {
        [user]: `${importing([turn, "x"], [turn, "_"])}\nfunc a(x int) {}\n`,
      }).details,
    ).toHaveLength(1);
  });

  it("names a variable that hides an imported package", () => {
    const hidden = (body: string) =>
      listed("GO_IMPORT_HIDDEN", {
        [user]: `${importing(["task/domain/turn"])}\n${body}\n`,
      }).details.map((detail) => detail.split(" hides ")[0]);
    expect(hidden("func a(turn int, x ...int) {}")).toEqual(["parameter turn"]);
    expect(hidden("func a(turn ...int) {}")).toEqual(["parameter turn"]);
    expect(hidden("func (turn *T) a() {}")).toEqual(["receiver turn"]);
    expect(hidden("func a() (turn int) { return }")).toEqual(["result turn"]);
    expect(hidden("func a() { x, turn := b() }")).toEqual(["variable turn"]);
    expect(hidden("func a() { var x, turn int }")).toEqual(["variable turn"]);
    expect(hidden("func a() {\n\tvar (\n\t\tturn = 1\n\t)\n}")).toEqual([
      "variable turn",
    ]);
    expect(hidden("var a = func(turn int) {}")).toEqual(["parameter turn"]);
    expect(
      hidden(
        "type F func(turn int)\n\nfunc a() func(turn int) {\n\treturn nil\n}\n\nfunc b(f func(turn turn.ID)) { c.turn = turn.New() }",
      ),
    ).toEqual([]);
  });
});
