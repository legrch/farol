import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, lends } from "../support/composition";

// The ChatGPT session state lives in apps/desktop/chat/session.ts and is tested
// there with injected ports. Nothing else checks which main-process state each
// port reads or writes, so a swapped getter or setter would pass every other
// test. This asserts the composition as text; it executes nothing from it.

const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);
const assemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/chat/assembly.ts",
);

const recoverSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/chat/recover.ts",
);

const statusSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/runtime/status.ts",
);

// `source` is the chat step, `owner` the assembly, `body` the builder there and
// `lent` what the step hands the assembly.
async function factoryBody() {
  const source = composition("chat");
  const owner = await readFile(assemblySource, "utf8");
  const begin = owner.indexOf("function chatGptSession() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = owner
    .slice(begin, owner.indexOf("\n  }\n", begin) + 4)
    .replace(/\s+/g, " ");
  const from = source.indexOf("const chatTasks = assembleChatTasks({");
  expect(from).toBeGreaterThanOrEqual(0);
  const lent = source
    .slice(from, source.indexOf("\n});\n", from) + 4)
    .replace(/\s+/g, " ");
  return { source, owner, body, lent };
}

describe("ChatGPT session wiring in main", () => {
  it("lends each cell as a late getter", async () => {
    const { owner, body, lent } = await factoryBody();
    for (const name of [
      "chatGptRoute",
      "goReadonlyConversation",
      "directChatStart",
      "window",
    ] as const) {
      expect(body).toContain(` ${name}: ports.${name},`);
      expect(lent).toContain(lends(name));
    }
    expect(body).toContain(" operationLedger: ports.operationLedger,");
    expect(owner).toContain("let chatGptSessionCache");
    // The retained conversation lives in the recovery cells.
    expect(lent).toContain(
      " recovery: cells.recovery, chatTask: cells.chatTask,",
    );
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
    // The session writes these two cells and nothing else.
    expect(body.match(/\.set,/g)).toHaveLength(2);
    expect(body).not.toContain("(value) => {");
  });

  it("shares each const owner and helper by reference", async () => {
    const { body, lent } = await factoryBody();
    for (const [name, lending] of [
      ["activeDesktopIdentity", " activeDesktopIdentity,"],
      ["buildIdentity", " buildIdentity,"],
      [
        "configurationFailure",
        " configurationFailure: base.configurationFailure,",
      ],
    ]) {
      expect(body).toContain(` ${name}: ports.${name},`);
      expect(lent).toContain(lending);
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
    const { owner } = await factoryBody();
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
    // state through the wrapper that is lent to it by its old name.
    const status = await readFile(statusSource, "utf8");
    expect(status).toContain(
      "chatgptConversationState: chatGptConversationState(),",
    );
    expect(composition("status").replace(/\s+/g, " ")).toContain(
      " chatGptConversationState: done.chatGptConversationState,",
    );
    const recovery = composition("recover").replace(/\s+/g, " ");
    expect(recovery).toContain(
      "recordObservation: (result: ChatGptTaskJournalResult) => configuration.recordChatGptObservation( done.chatGptJournalObservation(result), ),",
    );
    // Startup recovery writes each owner through its own setter: a swapped or
    // dropped mapping would publish state to the wrong owner.
    for (const [setter, member] of [
      ["setRecoverableTask", "task"],
      ["setObservationPersisted", "observationPersisted"],
      ["setStore", "conversationStore"],
      ["setConversation", "conversation"],
    ])
      expect(recovery).toContain(` ${setter}: cells.recovery.${member}.set,`);
    // Go recovers both kinds of journal, each told how this start began.
    for (const deep of [false, true])
      expect(recovery).toContain(
        `recoveredOperations(done.operationLedger, ${deep}, freshStartup)`,
      );
    expect(recovery).toContain(
      "publishDeepTests(deepTests, { setTests: cells.recovery.deepTests.set, setReady: cells.recovery.deepTestsReady.set, });",
    );
    const publisher = await readFile(recoverSource, "utf8");
    expect(publisher.replace(/\s+/g, " ")).toContain(
      "if (recovery.ready) ports.setTests(recovery.tests); ports.setReady(recovery.ready);",
    );
    expect(recovery).toContain(
      "const chatGptInitialUrl = retainedConversation.retainedUrl ?? chatGptUrl;",
    );
    for (const lent of [
      "chatGptConversationContinuity",
      "chatGptConversationAdmissionFailure",
      "retainChatGptConversation",
      "chatGptJournalObservation",
      "chatGptAppPreSubmitObservation",
      "attachmentStagingFailure",
      "discardPreparedChatGptTask",
      "selectedChatGptAttachmentPaths",
    ]) {
      expect(composition("configuration").replace(/\s+/g, " ")).toContain(
        ` ${lent}: done.${lent},`,
      );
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
    const everywhere =
      source + owner + composition("recover") + composition("status");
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
      expect(everywhere).not.toContain(fragment);
  });
});
