import * as React from "react";
import type { LogReadOptions } from "@/lib/api";
import type { LogContent } from "@/lib/types";

/** How much of a log is fetched at a time. */
const CHUNK = 1024 * 1024;


export type LogReader = (options: LogReadOptions) => Promise<LogContent>;

export interface LogFileView {
  /** The part of the file that is loaded. */
  text: string;
  /** Where the loaded part starts and ends in the file, in bytes. */
  start: number;
  end: number;
  totalSize: number;
  loading: boolean;
  error: string;
  /** Goes up each time the loaded part is replaced rather than extended. */
  version: number;
  hasEarlier: boolean;
  hasLater: boolean;
  loadEarlier: () => void;
  loadLater: () => void;
  /** Replace what is loaded with the part of the file around a byte offset. */
  loadAround: (offset: number) => Promise<void>;
  reload: () => void;
}

interface State {
  text: string;
  start: number;
  end: number;
  totalSize: number;
  loading: boolean;
  error: string;
  version: number;
}

const idle: State = {
  text: "",
  start: 0,
  end: 0,
  totalSize: 0,
  loading: false,
  error: "",
  version: 0,
};

/**
 * Loads a log file a piece at a time, starting with its end, which is where a
 * problem usually shows. A log can be hundreds of megabytes, so the whole file
 * is never fetched: earlier and later parts are added on request. The server
 * cuts each piece on line boundaries, so pieces join up cleanly.
 *
 * `key` names the file. A reply that arrives after the key has changed is
 * dropped, so clicking quickly through several files cannot leave one file's
 * name above another file's text.
 */
export function useLogFile(read: LogReader | null, key: string | null): LogFileView {
  const [state, setState] = React.useState<State>(idle);
  const readRef = React.useRef(read);
  readRef.current = read;
  // Counts loads, so a reply can tell whether it is still the one wanted.
  const generation = React.useRef(0);

  const run = React.useCallback(
    async (
      options: LogReadOptions,
      merge: (prev: State, data: LogContent, end: number) => State,
      fresh: boolean,
    ) => {
      const reader = readRef.current;
      if (!reader) return;
      const gen = fresh ? ++generation.current : generation.current;
      setState((prev) => ({ ...(fresh ? idle : prev), loading: true, error: "", version: gen }));
      try {
        const data = await reader(options);
        if (gen !== generation.current) return;
        const end = data.nextOffset ?? data.offset + data.content.length;
        setState((prev) => ({
          ...merge(prev, data, end),
          loading: false,
          error: "",
          version: gen,
        }));
      } catch (err) {
        if (gen !== generation.current) return;
        setState((prev) => ({
          ...prev,
          loading: false,
          error: err instanceof Error ? err.message : "Failed to load the log",
        }));
      }
    },
    [],
  );

  const replace = (_prev: State, data: LogContent, end: number): State => ({
    ...idle,
    text: data.content,
    start: data.offset,
    end,
    totalSize: data.totalSize,
  });

  const loadTail = React.useCallback(
    () => run({ tail: true, limit: CHUNK }, replace, true),
    [run],
  );

  React.useEffect(() => {
    if (!key || !readRef.current) {
      generation.current += 1;
      setState(idle);
      return;
    }
    void loadTail();
  }, [key, loadTail]);

  const { start, end, totalSize, loading } = state;

  const loadEarlier = React.useCallback(() => {
    if (loading || start <= 0) return;
    const from = Math.max(0, start - CHUNK);
    void run(
      { offset: from, limit: start - from },
      (prev, data) => ({
        ...prev,
        text: data.content + prev.text,
        start: data.offset,
        totalSize: data.totalSize,
      }),
      false,
    );
  }, [loading, start, run]);

  const loadLater = React.useCallback(() => {
    if (loading) return;
    void run(
      { offset: end, limit: CHUNK },
      (prev, data, nextEnd) => ({
        ...prev,
        text: prev.text + data.content,
        end: nextEnd,
        totalSize: data.totalSize,
      }),
      false,
    );
  }, [loading, end, run]);

  const loadAround = React.useCallback(
    (offset: number) =>
      // A quarter of the piece before the spot, the rest after it.
      run({ offset: Math.max(0, offset - CHUNK / 4), limit: CHUNK }, replace, true),
    [run],
  );

  return {
    ...state,
    hasEarlier: start > 0,
    hasLater: end < totalSize,
    loadEarlier,
    loadLater,
    loadAround,
    reload: () => void loadTail(),
  };
}
