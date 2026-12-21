// A toast is its text plus a count of how many times it was said. Saying the same text again bumps the count, so the
// toast shown restarts its clock and is announced afresh instead of being taken for the one already on screen.
export interface ToastSignal {
  message: string;
  seq: number;
}

export const quiet: ToastSignal = { message: '', seq: 0 };

export function say(prev: ToastSignal, message: string): ToastSignal {
  return { message, seq: prev.seq + 1 };
}

export function clear(prev: ToastSignal): ToastSignal {
  return { message: '', seq: prev.seq };
}
