import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useLiveEvent } from "@/hooks/useLiveStream";
import type { QueueItem, QueueSnapshot } from "@/lib/types";

interface DownloadsContextValue {
  snapshot: QueueSnapshot;
  /** Find the live queue entry for a mod, if it is queued/downloading/finished. */
  itemFor: (modId: number) => QueueItem | undefined;
}

const empty: QueueSnapshot = {
  processing: false,
  active: 0,
  total: 0,
  done: 0,
  failed: 0,
  paused: "",
  items: [],
};

const DownloadsContext = React.createContext<DownloadsContextValue>({
  snapshot: empty,
  itemFor: () => undefined,
});

export function useDownloads() {
  return React.useContext(DownloadsContext);
}

/**
 * Subscribes to the server-side download queue over SSE. State lives on the
 * server, so this reconnects cleanly after a reload and reflects in-progress
 * work immediately. Whenever a mod finishes downloading we invalidate mod
 * queries so each row flips to its new state as it completes, not only once
 * the whole batch is finished.
 */
export function DownloadsProvider({ children }: { children: React.ReactNode }) {
  const [snapshot, setSnapshot] = React.useState<QueueSnapshot>(empty);
  const queryClient = useQueryClient();
  const lastDone = React.useRef(0);

  const onMessage = React.useCallback(
    (data: string) => {
      try {
        const parsed = JSON.parse(data) as QueueSnapshot;
        const snap: QueueSnapshot = {
          ...parsed,
          failed: parsed.failed ?? 0,
          paused: parsed.paused ?? "",
          items: parsed.items ?? [],
        };
        setSnapshot(snap);
        // A mod that newly shows as downloaded has changed in the database, so
        // refetch the mod tables. Finished items leave the list after a while,
        // which lowers the count again; only a rise means news.
        const downloaded = snap.items.filter((i) => i.status === "done").length;
        if (downloaded > lastDone.current) {
          queryClient.invalidateQueries({ queryKey: ["mods"] });
        }
        lastDone.current = downloaded;
      } catch {
        /* ignore malformed events */
      }
    },
    [queryClient],
  );

  useLiveEvent("downloads", onMessage, {
    // Mods may have finished while the stream was down.
    onReconnect: () => queryClient.invalidateQueries({ queryKey: ["mods"] }),
  });

  const itemFor = React.useCallback(
    (modId: number) => snapshot.items.find((i) => i.id === modId),
    [snapshot],
  );

  return (
    <DownloadsContext.Provider value={{ snapshot, itemFor }}>
      {children}
    </DownloadsContext.Provider>
  );
}
