import { vi } from "vitest";

export function windowFixture(id = 1) {
  const listeners = new Map<string, () => void>();
  const window = {
    id,
    isVisible: vi.fn(() => false),
    isFocused: vi.fn(() => false),
    on: vi.fn((event: string, listen: () => void) => {
      listeners.set(event, listen);
    }),
    hide: vi.fn(),
    show: vi.fn(),
    focus: vi.fn(),
    close: vi.fn(),
    destroy: vi.fn(),
  };
  return { window, fire: (event: string) => listeners.get(event)?.() };
}
