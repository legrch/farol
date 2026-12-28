// Every elapsed-time deadline of a task or an open step is an absolute reading
// of this monotonic clock, so a wall-clock step or adjustment can neither
// extend nor shorten a window, and a runner's deadline rejection is judged
// against the same clock that raised it.
export const monotonicNow = (): number => performance.now();

// Probes are bounded against such a deadline with a real timer.
export const monotonicClock = {
  now: monotonicNow,
  after: (callback: () => void, ms: number) => {
    const timer = setTimeout(callback, ms);
    return () => clearTimeout(timer);
  },
};
