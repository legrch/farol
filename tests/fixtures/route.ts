import { vi, type Mock } from "vitest";

export const CONVERSATION = "https://chatgpt.com/c/abcdef123456";
export const HOME = "https://chatgpt.com/";

export type Contents = {
  id: number;
  url: string;
  destroyed: boolean;
  getURL: () => string;
  isDestroyed: () => boolean;
  executeJavaScript: Mock<
    (script: string, gesture?: boolean) => Promise<unknown>
  >;
};

export function contents(url: string, id = 7): Contents {
  const state: Contents = {
    id,
    url,
    destroyed: false,
    getURL: () => state.url,
    isDestroyed: () => state.destroyed,
    executeJavaScript: vi.fn(),
  };
  return state;
}

export type Surface = {
  webContents: Contents;
  destroyed: boolean;
  title: string | null;
  isDestroyed: () => boolean;
  setTitle: (title: string) => void;
  destroy: () => void;
};

export function surface(webContents: Contents): Surface {
  const state: Surface = {
    webContents,
    destroyed: false,
    title: null,
    isDestroyed: () => state.destroyed,
    setTitle: (title) => {
      state.title = title;
    },
    destroy: () => {
      state.destroyed = true;
    },
  };
  return state;
}
