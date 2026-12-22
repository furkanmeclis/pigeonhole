// One shared /api/events stream for the whole window. Subscribers get every SSE event plus a
// synthetic `open` event on each (re)connect, so they can refetch what they may have missed.

import { stream, type SseEvent } from "./api";

type Listener = (ev: SseEvent) => void;

const listeners = new Set<Listener>();
let stop: (() => void) | null = null;

function dispatch(ev: SseEvent) {
  for (const l of [...listeners]) {
    try {
      l(ev);
    } catch {
      // one broken listener must not starve the others
    }
  }
}

export function subscribe(fn: Listener): () => void {
  listeners.add(fn);
  if (!stop) {
    stop = stream("/api/events", {
      onEvent: dispatch,
      onOpen: () => dispatch({ event: "open", data: "" }),
    });
  }
  return () => {
    listeners.delete(fn);
  };
}

/** Parses an event's JSON payload; undefined if malformed. */
export function payload<T>(ev: SseEvent): T | undefined {
  try {
    return JSON.parse(ev.data) as T;
  } catch {
    return undefined;
  }
}
