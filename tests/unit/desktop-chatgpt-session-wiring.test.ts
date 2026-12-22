import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The ChatGPT session state lives in apps/desktop/chat/session.ts and is tested
// there with injected ports. Nothing else checks which main-process state each
// port reads or writes, so a swapped getter or setter would pass every other
// test. This asserts the wiring as text; it executes nothing from main.ts.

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

const statusSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/runtime/status.ts",
);

// `source` is main, `owner` the assembly, `body` the builder there and `lent`
// what main hands the assembly.
async function factoryBody() {
  const source = await readFile(mainSource, "utf8");
  const owner = await readFile(assemblySource, "utf8");
  const begin = owner.indexOf("function chatGptSession() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = owner
    .slice(begin, owner.indexOf("\n  }\n", begin) + 4)
    .replace(/\s+/g, " ");
  const from = source.indexOf("} = assembleChatTasks({");
  expect(from).toBeGreaterThanOrEqual(0);
  const lent = source
    .slice(from, source.indexOf("\n});\n", from) + 4)
    .replace(/\s+/g, " ");
  return { source, owner, body, lent };
}

describe("ChatGPT session wiring in main", () => {
  it("lends each main-process let as a late getter", async () => {
    const { source, owner, body, lent } = await factoryBody();
    for (const name of [
      "chatGptRoute",
      "goReadonlyConversation",
      "directChatStart",
      "window",
    ]) {
      expect(body).toContain(` ${name}: ports.${name},`);
      expect(lent).toContain(` ${name}: () => ${name},`);
    }
    expect(body).toContain(" chatGptTaskJournal: chatTask.journal.get,");
    // The lets stay declared in main: their other readers are untouched.
    for (const declaration of [
      "let chatGptRoute: ChatGptRoute | null = null;",
      "let goReadonlyConversation: GoReadonlyConversation | null = null;",
      "let directChatStart: DirectChatStart | null = null;",
      "let window: BrowserWindow | null = null;",
      "const chatTask = chatTaskCells();",
    ])
      expect(source).toContain(declaration);
    expect(owner).toContain("let chatGptSessionCache");
    // The retained conversation lives in the recovery cells.
    expect(source).toContain("\nconst recovery = recoveryCells();\n");
    expect(lent).toContain(" recovery, chatTask,");
  });

  it("gives each port the cell it names", async () => {
    const { body } = await factoryBody();
    for (const [port, member] of Object.entries({
      chatGptConversationStore: "conversationStore.get",
      setChatGptConversationStore: "conversationStore.set",
      chatGptConversation: "conversation.get",
      setChatGptConversation: "conversation.set",
    }))
      expect(body).toContain(` ${port}: recovery.${member},`);
    // The session writes these two cells and nothing else in main.
    expect(body.match(/\.set,/g)).toHaveLength(2);
    expect(body).not.toContain("(value) => {");
  });

  it("shares each const owner and main helper by reference", async () => {
    const { source, body, lent } = await factoryBody();
    for (const name of [
      "activeDesktopIdentity",
      "buildIdentity",
      "configurationFailure",
    ]) {
      expect(body).toContain(` ${name}: ports.${name},`);
      expect(lent).toContain(` ${name},`);
      // A shared owner must stay a const or a function, not become a lent `let`.
      expect(source).not.toMatch(new RegExp(`\\nlet ${name}\\b`));
    }
  });

  it("opens the real dialog and reads the real environment", async () => {
    const { body, lent } = await factoryBody();
    expect(body).toContain("showOpenDialog: ports.showOpenDialog,");
    expect(body).toContain("env: ports.env,");
    expect(lent).toContain(
      "showOpenDialog: (owner, options) => dialog.showOpenDialog(owner, options),",
    );
    expect(lent).toContain("env: process.env,");
  });

  it("keeps only thin wrappers, each reaching the one lazily built instance", async () => {
    const { source, owner } = await factoryBody();
    const flatOwner = owner.replace(/\s+/g, " ");
    for (const call of [
      "conversationState()",
      "admissionFailure()",
      "continuity()",
      "preSubmitObservation(code)",
      "retain(operationId, taskState)",
      "journalObservation(result)",
      "discardPrepared(operationId)",
      "selectedAttachmentPaths()",
      "attachmentStagingFailure(error)",
    ])
      expect(flatOwner).toContain(`{ return chatGptSession().${call}; }`);
    // Each keeps the name main binds, over that call.
    for (const [name, call] of [
      ["chatGptConversationState", "conversationState"],
      ["chatGptConversationAdmissionFailure", "admissionFailure"],
      ["chatGptConversationContinuity", "continuity"],
      ["chatGptAppPreSubmitObservation", "preSubmitObservation"],
      ["retainChatGptConversation", "retain"],
      ["chatGptJournalObservation", "journalObservation"],
      ["discardPreparedChatGptTask", "discardPrepared"],
      ["selectedChatGptAttachmentPaths", "selectedAttachmentPaths"],
      ["attachmentStagingFailure", "attachmentStagingFailure"],
    ]) {
      const at = flatOwner.indexOf(` ${name}(`);
      expect(at, name).toBeGreaterThanOrEqual(0);
      expect(
        flatOwner.slice(flatOwner.indexOf("return chatGptSession().", at)),
      ).toMatch(new RegExp(`^return chatGptSession\\(\\)\\.${call}\\(`));
    }
    // The bootstrap payload moved with the runtime status; it still reads the
    // state through the main wrapper that is lent to it by its old name.
    const status = await readFile(statusSource, "utf8");
    expect(status).toContain(
      "chatgptConversationState: chatGptConversationState(),",
    );
    expect(source.replace(/\s+/g, " ")).toContain(
      " productTasksState, currentConnectionStatus, chatGptConversationState,",
    );
    // The call sites that remain in main still reach them by the same names,
    // and the configuration ports are still given the main wrappers.
    expect(source.replace(/\s+/g, " ")).toContain(
      "recordObservation: (result) => startupConfiguration.recordChatGptObservation( chatGptJournalObservation(result), ),",
    );
    // Startup recovery writes each owner through its own setter: a swapped or
    // dropped mapping would publish state to the wrong owner.
    const flat = source.replace(/\s+/g, " ");
    expect(flat).toContain("setJournal: chatTask.journal.set,");
    for (const [setter, cell] of [
      ["setRecoverableTask", "task"],
      ["setObservationPersisted", "observationPersisted"],
      ["setStore", "conversationStore"],
      ["setConversation", "conversation"],
    ])
      expect(flat).toContain(` ${setter}: recovery.${cell}.set,`);
    expect(flat).toContain(
      "freshStartup, create: () => new PrivateChatGptTaskJournal(",
    );
    expect(flat).toContain(
      "if (deepTests.ready) recovery.deepTests.set(deepTests.tests); recovery.deepTestsReady.set(deepTests.ready);",
    );
    expect(flat).toContain(
      "const chatGptInitialUrl = retainedConversation.retainedUrl ?? chatGptUrl;",
    );
    for (const port of [
      "chatGptConversationContinuity,",
      "chatGptConversationAdmissionFailure,",
      "retainChatGptConversation,",
      "chatGptJournalObservation,",
      "chatGptAppPreSubmitObservation,",
      "attachmentStagingFailure,",
      "discardPreparedChatGptTask,",
      "selectedChatGptAttachmentPaths,",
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
      "const chatGptAppPreSubmitCodes",
      "chatgpt-page-app-binding-block/1",
      "chatgpt-page-task-recovery/1",
      "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
      "CHATGPT_CONVERSATION_STATE_FAILED",
      "markUnresolved(",
      "FAROL_E2E_ATTACHMENTS",
      "Choose up to four attachments",
      "ATTACHMENT_TYPE_UNSUPPORTED",
      "CHATGPT_ATTACHMENT_STAGING_FAILED",
    ])
      expect(source + owner).not.toContain(fragment);
  });
});
