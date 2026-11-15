import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Loader2, Play, RotateCcw, Square, Trash2 } from "lucide-react";
import { api } from "@/lib/api";
import { useServers } from "@/hooks/useServers";
import { useHeadlessLogs } from "@/hooks/useServerLogs";
import { useLogFile } from "@/hooks/useLogFile";
import { useUnsavedChanges } from "@/hooks/useUnsavedChanges";
import { formatDate, formatBytes, formatCpuPercent, formatMemoryOfHost } from "@/lib/utils";
import { LogPane } from "@/components/LogViewer";
import { QueryError } from "@/components/QueryError";
import { useConfirm } from "@/components/ui/confirm";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import type { HeadlessClientSnapshot, ServerStatus } from "@/lib/types";

function statusBadge(status: ServerStatus) {
  return <Badge variant="secondary">{status}</Badge>;
}

export function HeadlessTab({
  serverId,
  serverRunning,
}: {
  serverId: number;
  serverRunning: boolean;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const { headlessFor } = useServers();
  const liveClients = headlessFor(serverId);

  const headless = useQuery({
    queryKey: ["headless", serverId],
    queryFn: () => api.getHeadless(serverId),
    refetchInterval: (query) => {
      const clients = query.state.data?.clients ?? [];
      return clients.some((c) => c.status === "starting" || c.status === "stopping")
        ? 2000
        : false;
    },
  });

  // Empty until the saved count has loaded: applying a made-up 0 over a count
  // that has not arrived yet would remove every client.
  const [countInput, setCountInput] = useState("");
  const [selectedSlot, setSelectedSlot] = useState<number | null>(null);
  const [actionError, setActionError] = useState("");

  const savedCount = headless.data?.count;
  useEffect(() => {
    if (savedCount !== undefined) setCountInput(String(savedCount));
  }, [savedCount]);

  const wantedCount = parseInt(countInput, 10);
  const countDirty =
    savedCount !== undefined && Number.isFinite(wantedCount) && wantedCount !== savedCount;
  useUnsavedChanges("the headless client count", countDirty);

  // Prefer live SSE status, fall back to REST payload.
  const bySlot = new Map<number, HeadlessClientSnapshot>();
  for (const c of headless.data?.clients ?? []) {
    bySlot.set(c.slot, c);
  }
  for (const c of liveClients) {
    bySlot.set(c.slot, c);
  }
  const mergedClients = Array.from(bySlot.values()).sort((a, b) => a.slot - b.slot);
  const slotKey = mergedClients.map((c) => c.slot).join(",");

  useEffect(() => {
    if (!slotKey) {
      setSelectedSlot(null);
      return;
    }
    const slots = slotKey.split(",").map((s) => parseInt(s, 10));
    setSelectedSlot((prev) =>
      prev != null && slots.includes(prev) ? prev : slots[0],
    );
  }, [slotKey]);

  const selected = mergedClients.find((c) => c.slot === selectedSlot) ?? null;
  const hcRunning =
    selected?.status === "running" || selected?.status === "starting";

  const setCount = useMutation({
    mutationFn: (count: number) => api.setHeadlessCount(serverId, count),
    onSuccess: (data, count) => {
      setActionError("");
      toast.success(
        count === 1 ? "1 headless client configured" : `${count} headless clients configured`,
      );
      queryClient.setQueryData(["headless", serverId], data);
      queryClient.invalidateQueries({ queryKey: ["headless", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers", serverId] });
    },
    onError: (err) => {
      setActionError(err instanceof Error ? err.message : "Failed to update count");
    },
  });

  const startHc = useMutation({
    mutationFn: (slot: number) => api.startHeadless(serverId, slot),
    onSuccess: () => {
      setActionError("");
      queryClient.invalidateQueries({ queryKey: ["headless", serverId] });
    },
    onError: (err) => {
      setActionError(err instanceof Error ? err.message : "Start failed");
    },
  });

  const stopHc = useMutation({
    mutationFn: (slot: number) => api.stopHeadless(serverId, slot),
    onSuccess: () => {
      setActionError("");
      queryClient.invalidateQueries({ queryKey: ["headless", serverId] });
    },
    onError: (err) => {
      setActionError(err instanceof Error ? err.message : "Stop failed");
    },
  });

  const restartHc = useMutation({
    mutationFn: (slot: number) => api.restartHeadless(serverId, slot),
    onSuccess: () => {
      setActionError("");
      queryClient.invalidateQueries({ queryKey: ["headless", serverId] });
    },
    onError: (err) => {
      setActionError(err instanceof Error ? err.message : "Restart failed");
    },
  });

  const busy =
    setCount.isPending ||
    startHc.isPending ||
    stopHc.isPending ||
    restartHc.isPending;

  if (headless.isError) {
    return (
      <QueryError
        what="the headless clients"
        error={headless.error}
        onRetry={() => headless.refetch()}
        retrying={headless.isFetching}
      />
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader>
          <CardTitle className="text-base">Headless clients</CardTitle>
          <CardDescription>
            Run local headless clients against this server (
            <code className="text-xs">-client -connect=127.0.0.1</code>
            ). They start automatically when the dedicated server starts.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1">
              <Label htmlFor="hc-count">Count</Label>
              <Input
                id="hc-count"
                type="number"
                min={0}
                max={16}
                className="w-28"
                value={countInput}
                onChange={(e) => setCountInput(e.target.value)}
              />
            </div>
            <Button
              size="sm"
              disabled={busy || !countDirty}
              onClick={() => setCount.mutate(wantedCount)}
            >
              {setCount.isPending ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : null}
              Apply
            </Button>
            {!serverRunning && (parseInt(countInput, 10) || 0) > 0 && (
              <p className="text-xs text-muted-foreground">
                Start the dedicated server to launch headless clients.
              </p>
            )}
          </div>

          {actionError && (
            <p className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {actionError}
            </p>
          )}

          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Profile</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>PID</TableHead>
                <TableHead>CPU</TableHead>
                <TableHead>Memory</TableHead>
                <TableHead>Threads</TableHead>
                <TableHead className="text-right">Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {mergedClients.map((c) => {
                const running = c.status === "running" || c.status === "starting";
                return (
                  <TableRow
                    key={c.slot}
                    className={selectedSlot === c.slot ? "bg-accent/40" : undefined}
                    onClick={() => setSelectedSlot(c.slot)}
                  >
                    <TableCell className="font-medium">{c.profileName}</TableCell>
                    <TableCell>{statusBadge(c.status)}</TableCell>
                    <TableCell className="text-muted-foreground">
                      {c.pid > 0 ? c.pid : "—"}
                    </TableCell>
                    <TableCell className="tabular-nums text-muted-foreground">
                      {running ? formatCpuPercent(c.metrics?.cpuPercent) : "—"}
                    </TableCell>
                    <TableCell className="tabular-nums text-muted-foreground">
                      {running && c.metrics
                        ? `${formatBytes(c.metrics.memoryBytes)} (${formatMemoryOfHost(c.metrics.memoryBytes, c.metrics.memoryTotalBytes)})`
                        : "—"}
                    </TableCell>
                    <TableCell className="tabular-nums text-muted-foreground">
                      {running && c.metrics ? c.metrics.threads : "—"}
                    </TableCell>
                    <TableCell className="text-right">
                      <div
                        className="flex justify-end gap-1"
                        onClick={(e) => e.stopPropagation()}
                      >
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={busy || (!serverRunning && !running)}
                          onClick={() =>
                            running ? stopHc.mutate(c.slot) : startHc.mutate(c.slot)
                          }
                        >
                          {running ? (
                            <Square className="size-3.5" />
                          ) : (
                            <Play className="size-3.5" />
                          )}
                          {running ? "Stop" : "Start"}
                        </Button>
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={busy || !serverRunning}
                          onClick={() => restartHc.mutate(c.slot)}
                        >
                          <RotateCcw className="size-3.5" />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
              {!mergedClients.length && (
                <TableRow>
                  <TableCell colSpan={7} className="text-muted-foreground">
                    No headless clients configured. Set a count above to create slots.
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      {selected && (
        <HeadlessLogsPanel
          serverId={serverId}
          slot={selected.slot}
          profileName={selected.profileName}
          isRunning={!!hcRunning}
        />
      )}
    </div>
  );
}

function HeadlessLogsPanel({
  serverId,
  slot,
  profileName,
  isRunning,
}: {
  serverId: number;
  slot: number;
  profileName: string;
  isRunning: boolean;
}) {
  const queryClient = useQueryClient();
  const confirm = useConfirm();
  const { text, activePath } = useHeadlessLogs(serverId, slot, isRunning);
  const [view, setView] = useState<"live" | "file">(isRunning ? "live" : "file");
  const [selected, setSelected] = useState<string | null>(null);
  const file = useLogFile(
    selected ? (part) => api.getHeadlessLog(serverId, slot, selected, part) : null,
    selected ? `${serverId}/${slot}/${selected}` : null,
  );
  const [logError, setLogError] = useState("");

  const logs = useQuery({
    queryKey: ["headlessLogs", serverId, slot],
    queryFn: () => api.listHeadlessLogs(serverId, slot),
    refetchInterval: isRunning ? 2000 : false,
  });

  useEffect(() => {
    setSelected(null);
    setLogError("");
    setView(isRunning ? "live" : "file");
  }, [slot, isRunning]);

  useEffect(() => {
    if (!isRunning) {
      void queryClient.invalidateQueries({ queryKey: ["headlessLogs", serverId, slot] });
    }
  }, [isRunning, queryClient, serverId, slot]);

  const showingLive = isRunning && view === "live";

  // Opens a log file in the viewer; the file hook loads it, starting at its end.
  const loadArchived = (name: string) => {
    setLogError("");
    setSelected(name);
    setView("file");
  };

  const remove = useMutation({
    mutationFn: (name: string) => api.deleteHeadlessLog(serverId, slot, name),
    onSuccess: (_data, name) => {
      setLogError("");
      if (selected === name) {
        setSelected(null);
        setView(isRunning ? "live" : "file");
      }
      queryClient.invalidateQueries({ queryKey: ["headlessLogs", serverId, slot] });
    },
    onError: (err) => {
      setLogError(err instanceof Error ? err.message : "Failed to delete log");
    },
  });

  const download = useMutation({
    mutationFn: async (name: string | null) => {
      if (name) {
        await api.downloadHeadlessLog(serverId, slot, name);
        return;
      }
      const blob = new Blob([text || ""], { type: "text/plain;charset=utf-8" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `hc-${slot}-live-${new Date().toISOString().replace(/[:.]/g, "-")}.log`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    },
    onError: (err) => {
      setLogError(err instanceof Error ? err.message : "Failed to download log");
    },
  });

  const activeSessionName = activePath ? activePath.split(/[/\\]/).pop() : "";

  return (
    <div className="grid gap-4 lg:grid-cols-3">
      <Card className="lg:col-span-1">
        <CardHeader>
          <CardTitle className="text-base">HC logs</CardTitle>
          <CardDescription>
            RPT and session logs for {profileName}
          </CardDescription>
        </CardHeader>
        <CardContent className="max-h-96 overflow-y-auto">
          {logError && (
            <p className="mb-2 rounded-md border border-destructive/40 bg-destructive/10 px-2 py-1.5 text-xs text-destructive">
              {logError}
            </p>
          )}
          <ul className="text-sm">
            {isRunning && (
              <li>
                <button
                  type="button"
                  className={`mb-1 w-full rounded px-2 py-1 text-left hover:bg-accent ${
                    showingLive ? "bg-accent" : ""
                  }`}
                  onClick={() => setView("live")}
                >
                  <div className="font-medium">Live tail</div>
                  <div className="truncate text-xs text-muted-foreground">
                    {activePath || "Streaming…"}
                  </div>
                </button>
              </li>
            )}
            {(logs.data ?? []).map((l) => {
              const isActiveLive =
                isRunning &&
                (l.name === activeSessionName ||
                  (activePath && activePath.endsWith(l.name)));
              return (
                <li
                  key={l.name}
                  className={`group flex items-start gap-1 rounded ${
                    !showingLive && selected === l.name ? "bg-accent" : ""
                  }`}
                >
                  <button
                    type="button"
                    className="min-w-0 flex-1 px-2 py-1 text-left hover:bg-accent/80"
                    onClick={() => loadArchived(l.name)}
                  >
                    <div className="truncate font-medium">{l.name}</div>
                    <div className="text-xs text-muted-foreground">
                      {formatDate(l.modTime)} · {(l.size / 1024).toFixed(1)} KB
                      {isActiveLive ? " · active" : ""}
                    </div>
                  </button>
                  <div className="flex shrink-0 gap-0.5 py-1 pr-1 opacity-70 group-hover:opacity-100">
                    <Button
                      size="sm"
                      variant="ghost"
                      className="size-7 p-0"
                      title="Download"
                      disabled={download.isPending}
                      onClick={(e) => {
                        e.stopPropagation();
                        setLogError("");
                        download.mutate(l.name);
                      }}
                    >
                      <Download className="size-3.5" />
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      className="size-7 p-0"
                      title={
                        isActiveLive
                          ? "Stop the headless client to delete the active log"
                          : "Delete"
                      }
                      disabled={remove.isPending || !!isActiveLive}
                      onClick={async (e) => {
                        e.stopPropagation();
                        const ok = await confirm({
                          title: `Delete ${l.name}?`,
                          confirmLabel: "Delete log",
                          destructive: true,
                        });
                        if (ok) remove.mutate(l.name);
                      }}
                    >
                      <Trash2 className="size-3.5" />
                    </Button>
                  </div>
                </li>
              );
            })}
            {!logs.data?.length && (
              <li className="text-muted-foreground">No logs yet.</li>
            )}
          </ul>
        </CardContent>
      </Card>

      <Card className="lg:col-span-2">
        <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <CardTitle className="text-base">
              {showingLive ? "Live tail" : selected ? selected : "Log viewer"}
            </CardTitle>
            {showingLive && activePath && (
              <CardDescription className="truncate text-xs">{activePath}</CardDescription>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              size="sm"
              variant="outline"
              disabled={download.isPending || (!showingLive && !selected)}
              onClick={() => {
                setLogError("");
                download.mutate(showingLive ? null : selected);
              }}
            >
              <Download className="size-3.5" /> Download
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          <LogPane
            live={showingLive}
            liveText={text}
            file={file}
            fileName={selected}
            onSearchFile={
              selected
                ? (query) => api.searchHeadlessLog(serverId, slot, selected, query)
                : undefined
            }
          />
        </CardContent>
      </Card>
    </div>
  );
}
