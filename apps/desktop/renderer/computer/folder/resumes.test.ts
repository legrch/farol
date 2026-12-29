import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { folderWindow } from "../../../../../tests/fixtures/folders";
import { fixtureWorkspaceId } from "../../../../../tests/fixtures/guided-onboarding";
import { updateFolder } from "./update";
import { hold } from "./flow";
import { useFlowResumes } from "./resumes";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("offers Disconnect after a lost reply when the connection page reopens", async () => {
  const w = folderWindow();
  const Page = () => String(useFlowResumes(w.facade));
  const host = document.createElement("div");
  const root = createRoot(host);
  w.answers["computer.guide-folder"] = () => {
    w.apply({ kind: "connector.stop" });
    return null;
  };
  act(() => root.render(createElement(Page)));
  act(() => root.render(null));
  await updateFolder(w.port, fixtureWorkspaceId);
  act(() => root.render(createElement(Page)));
  expect(host.textContent).toBe("true");
  const command = w.commands[0];
  if (command?.kind !== "computer.guide-folder") throw Error("Missing guide");
  const operationId = command.operationId;
  act(() =>
    w.move({
      intents: {
        lost: {
          id: "lost",
          state: "unknown",
          code: null,
          guideOperationId: operationId,
          savedValueRead: true,
          guide: {
            operationId,
            state: "failed",
            step: "verify",
            leftStopped: true,
            reconnected: false,
          },
        },
      },
    }),
  );
  expect(host.textContent).toBe("false");
  expect(w.flow.stopped).toBe(true);
  act(() => root.unmount());
});

it("shows a page that a folder flow owes the connection, and when it ends", () => {
  const w = folderWindow();
  const Page = () => String(useFlowResumes(w.facade));
  const host = document.createElement("div");
  const root = createRoot(host);
  act(() => root.render(createElement(Page)));
  expect(host.textContent).toBe("false");
  act(() => hold(w.flow, true, () => true));
  expect(host.textContent).toBe("true");
  act(() => hold(w.flow, false));
  expect(host.textContent).toBe("false");
  act(() => root.unmount());
});
