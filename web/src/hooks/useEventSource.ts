import * as React from "react";
import { api, notifyUnauthorized } from "@/lib/api";

export type StreamState = "connecting" | "open" | "reconnecting";

/** How long a stream may be down before the app says so. Short blips stay quiet. */
const LOST_AFTER_MS = 3000;
const MAX_RETRY_MS = 15000;

// Streams that have been down for longer than LOST_AFTER_MS, by a per-hook key.
const lost = new Set<string>();
const listeners = new Set<() => void>();

function setLost(key: string, isLost: boolean) {
  if (lost.has(key) === isLost) return;
  if (isLost) lost.add(key);
  else lost.delete(key);
  listeners.forEach((fn) => fn());
}

function subscribe(fn: () => void) {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}

/** True while any live stream on the page has been disconnected for a few seconds. */
export function useLiveUpdatesLost(): boolean {
  return React.useSyncExternalStore(subscribe, () => lost.size > 0);
}

interface Options {
  /** Called when the stream comes back after having been down. */
  onReconnect?: () => void;
  /**
   * Named events to listen for, on a stream that labels its messages
   * ("event: servers"). Without it only unnamed messages are delivered.
   */
  events?: readonly string[];
}

/**
 * A server-sent event stream that reports its own health.
 *
 * A bare EventSource retries after a dropped connection but gives up for good
 * when the server answers with anything other than 200 (an expired session, a
 * proxy error page while Ideal restarts), and it does so silently. This hook
 * retries in that case too, sends the user to the login page when the session
 * is gone, and feeds useLiveUpdatesLost so the page can say that what it shows
 * may be stale.
 *
 * Pass null as the URL to keep the stream closed.
 */
export function useEventSource(
  url: string | null,
  onMessage: (data: string, event: string) => void,
  options?: Options,
): StreamState {
  const [state, setState] = React.useState<StreamState>("connecting");
  const key = React.useId();
  const eventNames = (options?.events ?? []).join(",");

  const onMessageRef = React.useRef(onMessage);
  onMessageRef.current = onMessage;
  const onReconnectRef = React.useRef(options?.onReconnect);
  onReconnectRef.current = options?.onReconnect;

  React.useEffect(() => {
    if (!url) {
      setState("connecting");
      return;
    }

    let source: EventSource | null = null;
    let disposed = false;
    let wasDown = false;
    let attempt = 0;
    let retryTimer: number | undefined;
    let lostTimer: number | undefined;

    const markDown = () => {
      wasDown = true;
      setState("reconnecting");
      if (lostTimer === undefined) {
        lostTimer = window.setTimeout(() => setLost(key, true), LOST_AFTER_MS);
      }
    };

    const markOpen = () => {
      window.clearTimeout(lostTimer);
      lostTimer = undefined;
      setLost(key, false);
      setState("open");
      attempt = 0;
      if (wasDown) {
        wasDown = false;
        onReconnectRef.current?.();
      }
    };

    const retry = () => {
      const delay = Math.min(1000 * 2 ** attempt, MAX_RETRY_MS);
      attempt += 1;
      retryTimer = window.setTimeout(async () => {
        if (disposed) return;
        try {
          const session = await api.session();
          if (disposed) return;
          if (!session.authenticated) {
            notifyUnauthorized();
            return;
          }
        } catch {
          // Ideal is not answering at all; keep trying.
        }
        if (!disposed) connect();
      }, delay);
    };

    const connect = () => {
      source = new EventSource(url);
      source.onopen = markOpen;
      source.onmessage = (e) => onMessageRef.current(e.data, "message");
      for (const name of eventNames ? eventNames.split(",") : []) {
        source.addEventListener(name, (e) =>
          onMessageRef.current((e as MessageEvent<string>).data, name),
        );
      }
      source.onerror = () => {
        markDown();
        // CONNECTING means the browser is already retrying by itself.
        if (source && source.readyState === EventSource.CLOSED) {
          source.close();
          retry();
        }
      };
    };

    setState("connecting");
    connect();

    return () => {
      disposed = true;
      source?.close();
      window.clearTimeout(retryTimer);
      window.clearTimeout(lostTimer);
      setLost(key, false);
    };
  }, [url, key, eventNames]);

  return state;
}
