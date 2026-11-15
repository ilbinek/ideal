import * as React from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEventSource } from "@/hooks/useEventSource";
import type {
  AllServersSnapshot,
  GameServer,
  HeadlessClientSnapshot,
  ServerStatus,
  ServerStatusSnapshot,
} from "@/lib/types";

const empty: AllServersSnapshot = { servers: [] };

const ServersContext = React.createContext<{
  snapshot: AllServersSnapshot;
  statusFor: (id: number) => ServerStatusSnapshot | undefined;
  headlessFor: (id: number) => HeadlessClientSnapshot[];
}>({
  snapshot: empty,
  statusFor: () => undefined,
  headlessFor: () => [],
});

export function useServers() {
  return React.useContext(ServersContext);
}

export function patchServerStatus(
  queryClient: QueryClient,
  serverId: number,
  status: ServerStatus,
) {
  queryClient.setQueryData<GameServer>(["servers", serverId], (old) =>
    old ? { ...old, status } : old,
  );
  queryClient.setQueryData<GameServer[]>(["servers"], (old) =>
    old?.map((s) => (s.id === serverId ? { ...s, status } : s)),
  );
}

function applySnapshotToCache(
  queryClient: QueryClient,
  snap: AllServersSnapshot,
) {
  const liveById = new Map(snap.servers.map((s) => [s.id, s]));

  queryClient.setQueryData<GameServer[]>(["servers"], (old) => {
    if (!old) return old;
    return old.map((srv) => {
      const live = liveById.get(srv.id);
      if (!live) return srv;
      return {
        ...srv,
        status: live.status,
        pid: live.pid,
        activeRpt: live.activeRpt,
      };
    });
  });

  for (const live of snap.servers) {
    queryClient.setQueryData<GameServer>(["servers", live.id], (old) => {
      if (!old) return old;
      return {
        ...old,
        status: live.status,
        pid: live.pid,
        activeRpt: live.activeRpt,
      };
    });
  }
}

export function ServersProvider({ children }: { children: React.ReactNode }) {
  const [snapshot, setSnapshot] = React.useState<AllServersSnapshot>(empty);
  const queryClient = useQueryClient();

  const onMessage = React.useCallback(
    (data: string) => {
      try {
        const parsed = JSON.parse(data) as Partial<AllServersSnapshot> | null;
        // With no servers the backend sends "servers": null, not an empty list.
        const snap: AllServersSnapshot = { ...parsed, servers: parsed?.servers ?? [] };
        setSnapshot(snap);
        applySnapshotToCache(queryClient, snap);
      } catch {
        /* ignore malformed events */
      }
    },
    [queryClient],
  );

  useEventSource("/api/servers/stream", onMessage, {
    // Whatever happened while the stream was down was missed, so reload the lists.
    onReconnect: () => queryClient.invalidateQueries({ queryKey: ["servers"] }),
  });

  const statusFor = React.useCallback(
    (id: number) => snapshot.servers.find((s) => s.id === id),
    [snapshot],
  );

  const headlessFor = React.useCallback(
    (id: number) => snapshot.servers.find((s) => s.id === id)?.headless ?? [],
    [snapshot],
  );

  return (
    <ServersContext.Provider value={{ snapshot, statusFor, headlessFor }}>
      {children}
    </ServersContext.Provider>
  );
}
