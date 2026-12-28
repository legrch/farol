import { describe, expect, it } from "vitest";
import {
  checkRouteOptions,
  protectsManualMessages,
  remoteWebPreferences,
  type ChatGptRouteOptions,
} from "./options";

const HOME = "https://chatgpt.com/";
const options = (over: Partial<ChatGptRouteOptions> = {}) => ({
  homeUrl: HOME,
  initialUrl: HOME,
  e2eOrigin: null,
  parent: () => null,
  ...over,
});

describe("the options of a route", () => {
  it.each([
    [{ homeUrl: "https://example.com/" }, "CHATGPT_INITIAL_URL_INVALID"],
    [{ initialUrl: "https://example.com/" }, "CHATGPT_INITIAL_URL_INVALID"],
    [{ e2eOrigin: "http://127.0.0.1:9" }, "CHATGPT_INITIAL_URL_INVALID"],
    [{ requiredAppName: " Farol" }, "CHATGPT_REQUIRED_APP_NAME_INVALID"],
  ])("refuses %o", (over, message) => {
    expect(() => checkRouteOptions(options(over))).toThrow(message);
  });

  it("accepts ChatGPT with a named app", () => {
    expect(() =>
      checkRouteOptions(options({ requiredAppName: "Farol DEV" })),
    ).not.toThrow();
  });

  it("protects the owner's own messages only where it is asked to", () => {
    expect(
      protectsManualMessages(options({ requiredAppName: "Farol DEV" })),
    ).toBe(false);
  });

  it("gives every page a sandbox and the partition of its route", () => {
    expect(remoteWebPreferences(options())).toMatchObject({
      partition: "persist:farol-app-chatgpt",
      sandbox: true,
      contextIsolation: true,
      nodeIntegration: false,
      webSecurity: true,
    });
    expect(
      remoteWebPreferences(options({ partition: "persist:farol-dev-chatgpt" }))
        .partition,
    ).toBe("persist:farol-dev-chatgpt");
  });
});
