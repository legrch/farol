import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The ChatGPT read-only and attachment pending-task helpers live in
// apps/desktop/chat/readonly.ts and are tested there with injected ports.
// Nothing else checks which main-process state each port reads or writes, that
// the one WeakMap of confirmations is still shared rather than copied, or that
// every consumer still gets the helpers by their old names, so a swapped getter
// or a port left on a stale copy would pass every other test. This asserts the
// wiring as text; it executes nothing from main.ts.

const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);
const mainSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);
const assemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/chat/assembly.ts",
);
const verificationSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/verification.ts",
);

function flat(text: string): string {
  return text.replace(/\s+/g, " ");
}

// `source` is main, `owner` the assembly, `body` the builder there and `lent`
// what main hands the assembly.
async function factoryBody() {
  const source = await readFile(mainSource, "utf8");
  const owner = await readFile(assemblySource, "utf8");
  const begin = owner.indexOf("function readonlyHost() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = flat(owner.slice(begin, owner.indexOf("\n  }\n", begin) + 4));
  const from = source.indexOf("} = assembleChatTasks({");
  expect(from).toBeGreaterThanOrEqual(0);
  const lent = flat(source.slice(from, source.indexOf("\n});\n", from) + 4));
  return { source, owner, body, lent };
}

describe("ChatGPT read-only host wiring in main", () => {
  it("lends each main-process let as a late getter and keeps it declared", async () => {
    const { source, owner, body, lent } = await factoryBody();
    for (const name of ["goChatStartupProfile", "desktopGoCore"]) {
      expect(body).toContain(`${name}: ports.${name},`);
      expect(lent).toContain(` ${name}: () => ${name},`);
    }
    expect(body).toContain(
      "pendingChatGptReadonlyTask: chatTask.readonlyTask.get,",
    );
    // The lets stay declared in main: their other readers are untouched.
    expect(source).toContain(
      "let goChatStartupProfile: ReturnType<typeof captureChatStartupProfile> = null;",
    );
    expect(source).toMatch(/\nlet desktopGoCore\b/);
    expect(source).toContain("const chatTask = chatTaskCells();");
    expect(owner).toContain("let readonlyHostCache");
  });

  it("gives the one setter the cell it names, and lends no other", async () => {
    const { body } = await factoryBody();
    expect(body).toContain(
      "setPendingChatGptReadonlyTask: chatTask.readonlyTask.set,",
    );
    expect(body.match(/\.set,/g)).toHaveLength(1);
    // The attachment task is never reached by the host.
    expect(body).not.toContain("attachmentTask");
  });

  it("shares each WeakMap by reference, one instance of each, and never copies it", async () => {
    const { source, owner, body, lent } = await factoryBody();
    expect(body).toContain(
      " readonlyAccountConfirmations: ports.readonlyAccountConfirmations, readonlyDiscardAttempts: ports.readonlyDiscardAttempts,",
    );
    expect(lent).toContain(
      " readonlyAccountConfirmations, readonlyDiscardAttempts,",
    );
    // Each is keyed by the pending task's identity, so exactly one is built.
    for (const name of [
      "readonlyAccountConfirmations",
      "readonlyDiscardAttempts",
    ]) {
      expect(
        source.match(new RegExp(`\\nconst ${name} = new WeakMap<`, "g")),
      ).toHaveLength(1);
      expect(source.match(new RegExp(`${name} = `, "g"))).toHaveLength(1);
      expect(source + owner).not.toMatch(
        new RegExp(`new WeakMap\\(\\s*${name}`),
      );
      expect(source + owner).not.toMatch(new RegExp(`\\.\\.\\.${name}`));
    }
    expect(
      flat(source).match(/new WeakMap< PendingChatGptReadonlyTask,/g),
    ).toHaveLength(2);
    // The configuration ports are lent the same confirmations, by the same name.
    const configured = source.indexOf("assembleConfiguration({");
    expect(configured).toBeGreaterThanOrEqual(0);
    expect(
      source.slice(configured, source.indexOf("\n});\n", configured)),
    ).toContain("\n  readonlyAccountConfirmations,\n");
    // Main only declares it and lends it: only the host reads or writes it.
    expect(source.match(/readonlyDiscardAttempts/g)).toHaveLength(2);
  });

  it("shares the discard helper by reference and keeps the authority construction in the desktop composition", async () => {
    const { source, owner, body } = await factoryBody();
    expect(body).toContain(" discardPreparedChatGptTask, }");
    expect(owner).toMatch(/\n  function discardPreparedChatGptTask\(/);
    // The host holds no authority port: the read-only verification authority is
    // built by the desktop composition (verification.ts, wired from main),
    // against the real authority types.
    for (const name of [
      "nativeWorkspace",
      "deriveTaskGrant",
      "createParticipantAuthority",
      "InMemoryAuthorityRepository",
      "InMemoryComputerApprovalRepository",
      "RunReadonlyComputerAction",
    ])
      expect(owner).not.toContain(name);
    const authority = await readFile(verificationSource, "utf8");
    expect(source).toContain(
      "createVerificationWorkspaceAction(nativeWorkspace);",
    );
    expect(authority).toContain(
      "const approvalCapabilities: AuthorityCapability[] = [",
    );
    expect(authority).toContain("const approval: ComputerApproval = {");
    expect(authority).toContain("const admission: TaskAdmission = {");
    expect(authority).toContain(
      "const grant = deriveTaskGrant(approval, admission, Date.now());",
    );
    expect(source).toContain(
      'import { assembleChatTasks } from "../../../apps/desktop/chat/assembly";',
    );
    expect(owner).toContain(
      'import { createReadonlyHost, type ReadonlyHostPorts } from "./readonly";',
    );
  });

  it("keeps only thin wrappers, each reaching the one lazily built instance", async () => {
    const { source, owner } = await factoryBody();
    const text = flat(owner);
    for (const [name, parameter] of [
      ["chatGptReadonlyTaskPreview", "pending"],
      ["chatGptAttachmentTaskPreview", "pending"],
      ["withdrawGoReadonlyAdmission", "admission"],
      ["discardPreparedReadonlyTask", "pending"],
    ]) {
      const at = text.indexOf(` ${name}( ${parameter}:`);
      expect(at, name).toBeGreaterThanOrEqual(0);
      const from = text.indexOf("{ return readonlyHost().", at);
      expect(text.slice(from, text.indexOf("},", from) + 1)).toBe(
        `{ return readonlyHost().${name}(${parameter}); }`,
      );
    }
    // The consumers still reach them by the same names: the configuration
    // ports and the workspace ports are given the main bindings.
    for (const port of [
      "chatGptAttachmentTaskPreview,",
      "chatGptReadonlyTaskPreview,",
      "discardPreparedReadonlyTask,",
      "withdrawGoReadonlyAdmission,",
      "verificationWorkspaceAction,",
    ]) {
      expect(source).toContain(`\n  ${port}\n`);
      const lent = port.slice(0, -1);
      expect(
        (await readFile(configurationAssemblySource, "utf8")).replace(
          /\s+/g,
          " ",
        ),
      ).toContain(` ${lent}: ports.${lent},`);
    }
  });

  it("leaves none of the moved bodies behind", async () => {
    const { source, owner } = await factoryBody();
    for (const fragment of [
      "chatgpt.readonly-task-preview",
      "chatgpt.attachment-task-preview",
      "withdrawReadIntent",
      "MAX_CHATGPT_CONTEXT_CHARACTERS",
    ])
      expect(source + owner).not.toContain(fragment);
  });

  it("clears the pending read-only task only through the two setter ports", async () => {
    const { source, owner } = await factoryBody();
    // The host's setter and the configuration setter are the cell's only
    // writers; nothing assigns or sets it directly.
    expect(source + owner).not.toMatch(/pendingChatGptReadonlyTask = /);
    expect(source + owner).not.toMatch(/readonlyTask\.set\(/);
    expect(
      source.match(
        /setPendingChatGptReadonlyTask: chatTask\.readonlyTask\.set,/g,
      ),
    ).toHaveLength(1);
    expect(
      owner.match(
        /setPendingChatGptReadonlyTask: chatTask\.readonlyTask\.set,/g,
      ),
    ).toHaveLength(1);
  });
});
