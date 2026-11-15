import * as React from "react";
import { useEventSource } from "@/hooks/useEventSource";

/** The named events Ideal sends on its live stream. */
export type LiveEvent = "servers" | "downloads" | "problems";

const EVENTS: readonly LiveEvent[] = ["servers", "downloads", "problems"];

type Handler = (data: string) => void;

interface LiveStream {
  subscribe: (event: LiveEvent, handler: Handler) => () => void;
  /** Runs the handler whenever the stream comes back after being down. */
  onReconnect: (handler: () => void) => () => void;
}

const LiveStreamContext = React.createContext<LiveStream | null>(null);

/**
 * Keeps the page's one live connection to Ideal open and hands its events to
 * whoever asked for them. Server status, the download queue and the problems
 * inbox all arrive on it: a browser allows only about six connections per site,
 * shared between tabs, so each feature opening its own stream would soon stall
 * the page.
 */
export function LiveStreamProvider({ children }: { children: React.ReactNode }) {
  const handlers = React.useRef(new Map<LiveEvent, Set<Handler>>());
  const reconnectHandlers = React.useRef(new Set<() => void>());
  // The last message of each kind, so a late subscriber starts with the current state.
  const latest = React.useRef(new Map<LiveEvent, string>());

  const onMessage = React.useCallback((data: string, event: string) => {
    const name = event as LiveEvent;
    latest.current.set(name, data);
    handlers.current.get(name)?.forEach((fn) => fn(data));
  }, []);

  useEventSource("/api/events/stream", onMessage, {
    events: EVENTS,
    onReconnect: () => reconnectHandlers.current.forEach((fn) => fn()),
  });

  const stream = React.useMemo<LiveStream>(
    () => ({
      subscribe: (event, handler) => {
        let set = handlers.current.get(event);
        if (!set) {
          set = new Set();
          handlers.current.set(event, set);
        }
        set.add(handler);
        const last = latest.current.get(event);
        if (last !== undefined) handler(last);
        return () => {
          set.delete(handler);
        };
      },
      onReconnect: (handler) => {
        reconnectHandlers.current.add(handler);
        return () => {
          reconnectHandlers.current.delete(handler);
        };
      },
    }),
    [],
  );

  return <LiveStreamContext.Provider value={stream}>{children}</LiveStreamContext.Provider>;
}

/**
 * Receive one kind of live event. The handler gets the raw JSON text; it is also
 * called once with the latest known message when it subscribes.
 */
export function useLiveEvent(
  event: LiveEvent,
  handler: Handler,
  options?: { onReconnect?: () => void },
) {
  const stream = React.useContext(LiveStreamContext);
  if (!stream) throw new Error("useLiveEvent must be used within LiveStreamProvider");

  const handlerRef = React.useRef(handler);
  handlerRef.current = handler;
  const reconnectRef = React.useRef(options?.onReconnect);
  reconnectRef.current = options?.onReconnect;

  React.useEffect(() => {
    const off = stream.subscribe(event, (data) => handlerRef.current(data));
    const offReconnect = stream.onReconnect(() => reconnectRef.current?.());
    return () => {
      off();
      offReconnect();
    };
  }, [stream, event]);
}
