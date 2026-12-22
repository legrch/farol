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

const statusSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/runtime/status.ts",
);

async function factoryBody(): Promise<{ source: string; body: string }> {
  const source = await readFile(mainSource, "utf8");
  const begin = source.indexOf("function chatGptSession() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = source
    .slice(begin, source.indexOf("\n}\n", begin) + 2)
    .replace(/\s+/g, " ");
  return { source, body };
}

describe("ChatGPT session wiring in main", () => {
  it("lends each main-process let as a late getter", async () => {
    const { source, body } = await factoryBody();
    for (const name of [
      "chatGptRoute",
      "goReadonlyConversation",
      "directChatStart",
      "chatGptTaskJournal",
      "window",
    ])
      expect(body).toContain(`${name}: () => ${name},`);
    // The lets stay declared in main: their other readers are untouched.
    for (const declaration of [
      "let chatGptRoute: ChatGptRoute | null = null;",
      "let goReadonlyConversation: GoReadonlyConversation | null = null;",
      "let directChatStart: DirectChatStart | null = null;",
      "let chatGptTaskJournal: PrivateChatGptTaskJournal | null = null;",
      "let window: BrowserWindow | null = null;",
    ])
      expect(source).toContain(declaration);
    expect(source).toContain("let chatGptSessionCache");
    // The retained conversation lives in the recovery cells.
    expect(source).toContain("\nconst recovery = recoveryCells();\n");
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
    const { source, body } = await factoryBody();
    for (const name of [
      "activeDesktopIdentity",
      "buildIdentity",
      "configurationFailure",
    ]) {
      expect(body).toContain(` ${name},`);
      // A shared owner must stay a const or a function, not become a lent `let`.
      expect(source).not.toMatch(new RegExp(`\\nlet ${name}\\b`));
    }
  });

  it("opens the real dialog and reads the real environment", async () => {
    const { body } = await factoryBody();
    expect(body).toContain(
      "showOpenDialog: (owner, options) => dialog.showOpenDialog(owner, options),",
    );
    expect(body).toContain("env: process.env,");
  });

  it("keeps only thin wrappers in main, each reaching the one lazily built instance", async () => {
    const { source } = await factoryBody();
    for (const [header, call] of [
      [
        'function chatGptConversationState():\n  "new" | "retained" | "review_required" | "unavailable" {',
        "chatGptSession().conversationState()",
      ],
      [
        "function chatGptConversationAdmissionFailure(): ProductConfigurationResult | null {",
        "chatGptSession().admissionFailure()",
      ],
      [
        'function chatGptConversationContinuity():\n  "retained" | "not_observed" | "review_required" | "unavailable" {',
        "chatGptSession().continuity()",
      ],
      [
        "function chatGptAppPreSubmitObservation(code: string | null) {",
        "chatGptSession().preSubmitObservation(code)",
      ],
      [
        'function retainChatGptConversation(\n  operationId: string,\n  taskState:\n    | "completed"\n    | "not_authenticated"\n    | "failed_before_submit"\n    | "outcome_unknown",\n): Promise<"retained" | "not_observed" | "review_required" | "unavailable"> {',
        "chatGptSession().retain(operationId, taskState)",
      ],
      [
        "function chatGptJournalObservation(result: ChatGptTaskJournalResult) {",
        "chatGptSession().journalObservation(result)",
      ],
      [
        "function discardPreparedChatGptTask(operationId: string): Promise<boolean> {",
        "chatGptSession().discardPrepared(operationId)",
      ],
      [
        'function selectedChatGptAttachmentPaths(): Promise<\n  readonly string[] | "cancelled" | "invalid"\n> {',
        "chatGptSession().selectedAttachmentPaths()",
      ],
      [
        "function attachmentStagingFailure(error: unknown): ProductConfigurationResult {",
        "chatGptSession().attachmentStagingFailure(error)",
      ],
    ] as const) {
      const begin = source.indexOf(header);
      expect(begin, header).toBeGreaterThanOrEqual(0);
      expect(source.slice(begin, source.indexOf("\n}\n", begin) + 3)).toBe(
        `${header}\n  return ${call};\n}\n`,
      );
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
    expect(flat).toContain(
      "setJournal: (value) => { chatGptTaskJournal = value; },",
    );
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
    const { source } = await factoryBody();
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
      expect(source).not.toContain(fragment);
  });
});
