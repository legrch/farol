import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The ChatGPT route builders live in apps/desktop/task/route.ts and are tested
// there with injected ports. Nothing else checks which main-process state each
// port reads, so a swapped getter would pass every other test. This asserts the
// wiring as text; it executes nothing from main.ts.

const mainSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);
const assemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/assembly.ts",
);

// `source` is main, `owner` the assembly, `body` the builder there and `lent`
// what main hands the assembly.
async function factoryBody() {
  const source = await readFile(mainSource, "utf8");
  const owner = await readFile(assemblySource, "utf8");
  const begin = owner.indexOf("function taskRoutes() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = owner
    .slice(begin, owner.indexOf("\n  }\n", begin) + 4)
    .replace(/\s+/g, " ");
  const from = source.indexOf("} = assembleTasks({");
  expect(from).toBeGreaterThanOrEqual(0);
  const lent = source
    .slice(from, source.indexOf("\n});\n", from) + 4)
    .replace(/\s+/g, " ");
  return { source, owner, body, lent };
}

describe("task routes wiring in main", () => {
  it("lends each main-process let as a late getter", async () => {
    const { source, owner, body, lent } = await factoryBody();
    for (const name of ["window", "chatGptHomeUrl", "chatGptE2eOrigin"])
      expect(lent).toContain(` ${name}: () => ${name},`);
    expect(body).toContain(
      "window, chatGptHomeUrl, chatGptE2eOrigin: ports.chatGptE2eOrigin,",
    );
    // The lets stay declared in main: their other readers are untouched.
    for (const declaration of [
      "let window: BrowserWindow | null = null;",
      "let chatGptHomeUrl = CHATGPT_HOME;",
      "let chatGptE2eOrigin: string | null = null;",
    ])
      expect(source).toContain(declaration);
    expect(owner).toContain("let taskRoutesCache");
  });

  it("shares each const owner and main helper by reference", async () => {
    const { owner, body, lent } = await factoryBody();
    for (const name of [
      "managedChatGptRoutes",
      "liveTaskRegistry",
      "liveTaskConversationUrls",
      "channels",
      "persistLiveTaskState",
      "surfaceLiveTaskPersistenceFailure",
      "setLiveTaskLifecycle",
    ]) {
      expect(body).toContain(` ${name},`);
      // A shared owner must stay a const, not become a lent `let`.
      expect(owner).not.toMatch(new RegExp(`\\blet ${name}\\b`));
    }
    for (const name of [
      "activeDesktopIdentity",
      "displayProductName",
      "runtimeEnvironment",
    ]) {
      expect(body).toContain(` ${name}: ports.${name},`);
      expect(lent).toContain(` ${name},`);
    }
    for (const [name, given] of [
      [
        "chatGptWindowPresentationOption",
        "() => chatGptWindowPresentationOption()",
      ],
      [
        "liveChatGptSurfaceFactory",
        "(taskId) => liveChatGptSurfaceFactory(taskId)",
      ],
    ]) {
      expect(body).toContain(` ${name}: ports.${name},`);
      expect(lent).toContain(` ${name}: ${given},`);
    }
  });

  it("builds the real route, writes stderr unchanged and reads the real environment", async () => {
    const { body, lent } = await factoryBody();
    expect(body).toContain(
      "openRoute: (options) => new ChatGptRoute(options),",
    );
    expect(body).toContain(
      "writeStderr: (text) => { process.stderr.write(text); },",
    );
    expect(body).toContain(" env, }");
    expect(lent).toContain(" env: process.env,");
  });

  it("keeps only thin wrappers, reaching the one lazily built instance", async () => {
    const { source, owner } = await factoryBody();
    const wrapper = (header: string, call: string) => {
      const text = `${header}\n  ${call};\n}\n`.replace(/^(?=.)/gm, "  ");
      expect(owner, header).toContain(text);
    };
    wrapper(
      "function createManagedChatGptRoute(\n  options: ChatGptRouteOptions,\n): ChatGptRoute {",
      "return taskRoutes().managed(options)",
    );
    wrapper(
      "function createLiveChatGptRoute(\n  taskId: string,\n  label: string,\n  initialUrl?: string,\n): ChatGptRoute {",
      "return taskRoutes().live(taskId, label, initialUrl)",
    );
    wrapper(
      "function createContextSummaryFallbackRoute(\n  binding: ContextBinding,\n  recoveredConversationUrl?: string,\n): ChatGptRoute {",
      "return taskRoutes().contextSummaryFallback(\n    binding,\n    recoveredConversationUrl,\n  )",
    );
    // None of the moved bodies is left behind.
    for (const fragment of [
      "FAROL_UPDATE_ADMISSION_DIAGNOSTIC",
      "FAROL_PROFILE_PREPARATION_DIAGNOSTIC",
      "farol-e2e-task",
      "recordConversationUrl",
      "recordTaskActivity",
      "Context recovery",
    ]) {
      expect(source).not.toContain(fragment);
      expect(owner).not.toContain(fragment);
    }
  });
});
