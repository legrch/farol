import type { ChatGptRouteOptions } from "../../../src/apps/desktop/chatgpt/route";
import type { TaskOwner } from "./owner";

// The three ChatGPT route builders: the managed route every ChatGPT surface
// shares, the live route a saved task owns and the context-summary fallback.
// Main keeps every owner and the window; each `let` there is a late getter
// here, so a change made while a route is built is seen at use.
// The route class itself is the `openRoute` port, so what is built is the
// caller's route type and nothing here knows how a route opens a surface.

export type TaskRoutesPorts<Route> = Readonly<{
  window: ChatGptRouteOptions["parent"];
  chatGptHomeUrl: () => string;
  chatGptE2eOrigin: () => string | null;
  managedChatGptRoutes: Set<Route>;
  owner: Pick<TaskOwner, "ref" | "observe">;
  activeDesktopIdentity: Readonly<{
    chatGptPartition: NonNullable<ChatGptRouteOptions["partition"]>;
    displayName: string;
  }>;
  channels: Readonly<{ browserHistoryState: string }>;
  displayProductName: string;
  runtimeEnvironment: string;
  chatGptWindowPresentationOption: () => Pick<
    ChatGptRouteOptions,
    "windowPresentation"
  >;
  liveChatGptSurfaceFactory: (
    taskId: string,
  ) => NonNullable<ChatGptRouteOptions["surfaceFactory"]>;
  openRoute: (options: ChatGptRouteOptions) => Route;
  writeStderr: (text: string) => void;
  env: Readonly<Record<string, string | undefined>>;
}>;

export function createTaskRoutes<Route>(ports: TaskRoutesPorts<Route>) {
  const {
    window,
    chatGptHomeUrl,
    chatGptE2eOrigin,
    managedChatGptRoutes,
    owner,
    activeDesktopIdentity,
    channels,
    displayProductName,
    runtimeEnvironment,
    chatGptWindowPresentationOption,
    liveChatGptSurfaceFactory,
    openRoute,
    writeStderr,
    env,
  } = ports;

  function createManagedChatGptRoute(options: ChatGptRouteOptions): Route {
    let route: Route;
    route = openRoute({
      ...options,
      partition: activeDesktopIdentity.chatGptPartition,
      ...(runtimeEnvironment === "dev"
        ? {
            requiredAppName: activeDesktopIdentity.displayName,
            title:
              options.title ?? `ChatGPT · ${activeDesktopIdentity.displayName}`,
          }
        : {}),
      onUpdateAdmissionDiagnostic: (diagnostic) => {
        // Fixed classifications only. The browser route contains observer errors,
        // so diagnostics cannot alter an update admission or release outcome.
        writeStderr(
          `FAROL_UPDATE_ADMISSION_DIAGNOSTIC ${diagnostic.stage}:${diagnostic.reason}\n`,
        );
        options.onUpdateAdmissionDiagnostic?.(diagnostic);
      },
      onProfilePreparationDiagnostic: (diagnostic) => {
        if (runtimeEnvironment === "dev")
          writeStderr(
            `FAROL_PROFILE_PREPARATION_DIAGNOSTIC ${JSON.stringify(diagnostic)}\n`,
          );
        options.onProfilePreparationDiagnostic?.(diagnostic);
      },
      onDisposed: () => managedChatGptRoutes.delete(route),
    });
    managedChatGptRoutes.add(route);
    return route;
  }

  function createLiveChatGptRoute(
    taskId: string,
    label: string,
    initialUrl = chatGptHomeUrl(),
  ): Route {
    let routeHomeUrl = chatGptHomeUrl();
    let routeInitialUrl = initialUrl;
    if (chatGptE2eOrigin() !== null) {
      const fixtureUrl = new URL(chatGptHomeUrl());
      fixtureUrl.searchParams.set("farol-e2e-task", taskId);
      routeHomeUrl = fixtureUrl.href;
      if (initialUrl === chatGptHomeUrl()) routeInitialUrl = routeHomeUrl;
    }
    // What the route reports about its own page. A task that is gone takes no
    // report, and the owner surfaces its own failed save.
    const recordConversationUrl = (conversationUrl: string | null) => {
      const ref = owner.ref(taskId);
      if (ref) void owner.observe(ref, { conversation: conversationUrl });
    };
    const recordTaskActivity = (
      state: "idle" | "running" | "outcome_unknown",
    ) => {
      const ref = owner.ref(taskId);
      if (ref) void owner.observe(ref, { activity: state });
    };
    return createManagedChatGptRoute({
      homeUrl: routeHomeUrl,
      initialUrl: routeInitialUrl,
      e2eOrigin: chatGptE2eOrigin(),
      parent: () => window(),
      ...chatGptWindowPresentationOption(),
      surfaceFactory: liveChatGptSurfaceFactory(taskId),
      onNavigationHistoryChanged: (state) =>
        window()?.webContents.send(channels.browserHistoryState, {
          taskId,
          ...state,
        }),
      title: `${label} · ${displayProductName}`,
      onClosed: (conversationUrl, taskRunning) => {
        recordConversationUrl(conversationUrl);
        recordTaskActivity(taskRunning ? "outcome_unknown" : "idle");
      },
      onConversationChanged: recordConversationUrl,
      onTaskActivityChanged: recordTaskActivity,
      ...(env.FAROL_E2E === "1" && chatGptE2eOrigin() !== null
        ? { taskTimeoutMs: 5_000, taskPollMs: 50 }
        : {}),
    });
  }

  function createContextSummaryFallbackRoute(
    binding: Readonly<{ taskId: string }>,
    recoveredConversationUrl?: string,
  ): Route {
    let initialUrl = recoveredConversationUrl ?? chatGptHomeUrl();
    if (recoveredConversationUrl === undefined && chatGptE2eOrigin() !== null) {
      const fixtureUrl = new URL(initialUrl);
      fixtureUrl.searchParams.set(
        "farol-e2e-task",
        `context-${binding.taskId}`,
      );
      initialUrl = fixtureUrl.href;
    }
    return createManagedChatGptRoute({
      homeUrl: chatGptHomeUrl(),
      initialUrl,
      e2eOrigin: chatGptE2eOrigin(),
      parent: () => window(),
      ...chatGptWindowPresentationOption(),
      title: `Context recovery · ${displayProductName}`,
      ...(env.FAROL_E2E === "1" && chatGptE2eOrigin() !== null
        ? { taskTimeoutMs: 5_000, taskPollMs: 50 }
        : {}),
    });
  }

  return {
    managed: createManagedChatGptRoute,
    live: createLiveChatGptRoute,
    contextSummaryFallback: createContextSummaryFallbackRoute,
  };
}
