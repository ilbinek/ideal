import * as React from "react";
import { useEventSource } from "@/hooks/useEventSource";

/**
 * Tail of a log stream. Each (re)connection starts with a block of history, so
 * the buffer is cleared when the stream comes back; otherwise that block would
 * be appended to what is already shown.
 */
function useLogStream(url: string | null) {
  const [lines, setLines] = React.useState<string[]>([]);
  const [activePath, setActivePath] = React.useState("");

  React.useEffect(() => {
    setLines([]);
    setActivePath("");
  }, [url]);

  const onMessage = React.useCallback((raw: string) => {
    try {
      const data = JSON.parse(raw) as { chunk: string; path: string };
      if (data.path) setActivePath(data.path);
      if (data.chunk) {
        setLines((prev) => {
          const next = [...prev, data.chunk];
          if (next.length > 500) return next.slice(-400);
          return next;
        });
      }
    } catch {
      /* ignore malformed events */
    }
  }, []);

  useEventSource(url, onMessage, { onReconnect: () => setLines([]) });

  return { lines, activePath, text: lines.join("") };
}

export function useServerLogs(serverId: number, enabled: boolean) {
  return useLogStream(enabled && serverId ? `/api/servers/${serverId}/logs/stream` : null);
}

export function useHeadlessLogs(serverId: number, slot: number, enabled: boolean) {
  return useLogStream(
    enabled && serverId && slot >= 1
      ? `/api/servers/${serverId}/headless/${slot}/logs/stream`
      : null,
  );
}

const idleInstall = {
  branchId: 0,
  installing: false,
  message: "",
  percentage: 0,
  error: "",
};

export function useBranchInstall() {
  const [snapshot, setSnapshot] = React.useState(idleInstall);

  const onMessage = React.useCallback((raw: string) => {
    try {
      setSnapshot({ ...idleInstall, ...JSON.parse(raw) });
    } catch {
      /* ignore malformed events */
    }
  }, []);

  useEventSource("/api/branches/install/stream", onMessage);

  return snapshot;
}
