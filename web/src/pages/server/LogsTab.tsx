import { useCallback, useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Loader2, Trash2 } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { useServerLogs } from "@/hooks/useServerLogs";
import { useLogFile } from "@/hooks/useLogFile";
import { formatDate } from "@/lib/utils";
import { LogPane } from "@/components/LogViewer";
import { useConfirm } from "@/components/ui/confirm";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { LiveMetricsCard } from "./metrics";

export function LogsTab({ serverId, isRunning }: { serverId: number; isRunning: boolean }) {
  const toast = useToast();
  const confirm = useConfirm();
  const queryClient = useQueryClient();
  const { text, activePath } = useServerLogs(serverId, isRunning);
  const [view, setView] = useState<"live" | "file">(isRunning ? "live" : "file");
  const [logError, setLogError] = useState("");
  const logs = useQuery({
    queryKey: ["serverLogs", serverId],
    queryFn: () => api.listServerLogs(serverId),
    refetchInterval: isRunning ? 2000 : false,
  });
  const [viewed, setViewed] = useState<string | null>(null);
  const file = useLogFile(
    viewed ? (part) => api.getServerLog(serverId, viewed, part) : null,
    viewed ? `${serverId}/${viewed}` : null,
  );
  const [checked, setChecked] = useState<Set<string>>(() => new Set());

  useEffect(() => {
    if (!isRunning) {
      void queryClient.invalidateQueries({ queryKey: ["serverLogs", serverId] });
    }
  }, [isRunning, queryClient, serverId]);

  const logNames = useMemo(
    () => new Set((logs.data ?? []).map((l) => l.name)),
    [logs.data],
  );

  useEffect(() => {
    setChecked((prev) => {
      let changed = false;
      const next = new Set<string>();
      for (const name of prev) {
        if (logNames.has(name)) next.add(name);
        else changed = true;
      }
      return changed || next.size !== prev.size ? next : prev;
    });
  }, [logNames]);

  useEffect(() => {
    if (isRunning) {
      setView((v) => (v === "file" && viewed ? "file" : "live"));
    } else {
      setView("file");
    }
  }, [isRunning, viewed]);

  const showingLive = isRunning && view === "live";

  const activeSessionName = activePath ? activePath.split(/[/\\]/).pop() : "";

  const isActiveLog = useCallback(
    (name: string) =>
      !!(
        isRunning &&
        (name === activeSessionName || (activePath && activePath.endsWith(name)))
      ),
    [isRunning, activeSessionName, activePath],
  );

  const allLogNames = (logs.data ?? []).map((l) => l.name);
  const allChecked =
    allLogNames.length > 0 && allLogNames.every((n) => checked.has(n));
  const someChecked = allLogNames.some((n) => checked.has(n)) && !allChecked;

  const toggleOne = (name: string) => {
    setChecked((prev) => {
      const next = new Set(prev);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });
  };

  const toggleAll = () => {
    if (allChecked) setChecked(new Set());
    else setChecked(new Set(allLogNames));
  };

  // Opens a log file in the viewer; the file hook loads it, starting at its end.
  const loadArchived = useCallback((name: string) => {
    setLogError("");
    setViewed(name);
    setView("file");
  }, []);

  // When stopped, auto-open the newest historic log so the viewer isn't blank.
  useEffect(() => {
    if (isRunning || viewed || !logs.data?.length) return;
    const newest = logs.data[0]?.name;
    if (newest) loadArchived(newest);
  }, [isRunning, logs.data, viewed, loadArchived]);

  const remove = useMutation({
    mutationFn: (name: string) => api.deleteServerLog(serverId, name),
    onSuccess: (_data, name) => {
      setLogError("");
      setChecked((prev) => {
        if (!prev.has(name)) return prev;
        const next = new Set(prev);
        next.delete(name);
        return next;
      });
      if (viewed === name) {
        setViewed(null);
        setView(isRunning ? "live" : "file");
      }
      queryClient.invalidateQueries({ queryKey: ["serverLogs", serverId] });
      toast.success("Log deleted");
    },
    onError: (err) => {
      setLogError(err instanceof Error ? err.message : "Failed to delete log");
    },
  });

  const removeMany = useMutation({
    mutationFn: (names: string[]) => api.deleteServerLogs(serverId, names),
    onSuccess: (res) => {
      setLogError("");
      setChecked(new Set());
      if (viewed && res.deleted.includes(viewed)) {
        setViewed(null);
        setView(isRunning ? "live" : "file");
      }
      queryClient.invalidateQueries({ queryKey: ["serverLogs", serverId] });
      if (res.failed.length === 0) {
        toast.success(
          res.deleted.length === 1
            ? "Log deleted"
            : `Deleted ${res.deleted.length} logs`,
        );
      } else if (res.deleted.length === 0) {
        toast.error(
          "Delete failed",
          res.failed.map((f) => `${f.name}: ${f.error}`).join("; "),
        );
      } else {
        toast.error(
          `Deleted ${res.deleted.length}, failed ${res.failed.length}`,
          res.failed.map((f) => `${f.name}: ${f.error}`).join("; "),
        );
      }
    },
    onError: (err) => {
      setLogError(err instanceof Error ? err.message : "Failed to delete logs");
    },
  });

  const download = useMutation({
    mutationFn: async (name: string | null) => {
      if (name) {
        await api.downloadServerLog(serverId, name);
        return;
      }
      const blob = new Blob([text || ""], { type: "text/plain;charset=utf-8" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `live-${serverId}-${new Date().toISOString().replace(/[:.]/g, "-")}.log`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    },
    onError: (err) => {
      setLogError(err instanceof Error ? err.message : "Failed to download log");
    },
  });

  const downloadMany = useMutation({
    mutationFn: async (names: string[]) => {
      const failed: string[] = [];
      for (const name of names) {
        try {
          await api.downloadServerLog(serverId, name);
        } catch (e) {
          failed.push(`${name}${e instanceof ApiError ? `: ${e.message}` : ""}`);
        }
      }
      return { ok: names.length - failed.length, failed };
    },
    onSuccess: (res) => {
      setLogError("");
      if (res.failed.length === 0) {
        toast.success(
          res.ok === 1 ? "Download started" : `Downloading ${res.ok} logs`,
        );
      } else if (res.ok === 0) {
        toast.error("Download failed", res.failed.join("; "));
      } else {
        toast.error(
          `Downloaded ${res.ok}, failed ${res.failed.length}`,
          res.failed.join("; "),
        );
      }
    },
    onError: (err) => {
      setLogError(err instanceof Error ? err.message : "Failed to download logs");
    },
  });

  const busy =
    remove.isPending ||
    removeMany.isPending ||
    download.isPending ||
    downloadMany.isPending;
  const checkedList = Array.from(checked);

  return (
    <div className="flex flex-col gap-4">
      <LiveMetricsCard serverId={serverId} />

      <div className="grid gap-4 lg:grid-cols-3">
      <Card className="lg:col-span-1">
        <CardHeader className="space-y-3">
          <div>
            <CardTitle className="text-base">Log files</CardTitle>
            <CardDescription>
              Session logs and Arma RPT files under this server instance.
            </CardDescription>
          </div>
          {checked.size > 0 && (
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-sm text-muted-foreground">
                {checked.size} selected
              </span>
              <Button
                size="sm"
                variant="outline"
                disabled={busy}
                onClick={() => {
                  setLogError("");
                  downloadMany.mutate(checkedList);
                }}
              >
                {downloadMany.isPending ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <Download className="size-3.5" />
                )}
                Download
              </Button>
              <Button
                size="sm"
                variant="destructive"
                disabled={busy}
                onClick={async () => {
                  const what = `${checked.size} log${checked.size === 1 ? "" : "s"}`;
                  const ok = await confirm({
                    title: `Delete ${what}?`,
                    confirmLabel: `Delete ${what}`,
                    destructive: true,
                  });
                  if (!ok) return;
                  setLogError("");
                  removeMany.mutate(checkedList);
                }}
              >
                {removeMany.isPending ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <Trash2 className="size-3.5" />
                )}
                Delete
              </Button>
            </div>
          )}
        </CardHeader>
        <CardContent className="max-h-96 overflow-y-auto">
          {logError && (
            <p className="mb-2 rounded-md border border-destructive/40 bg-destructive/10 px-2 py-1.5 text-xs text-destructive">
              {logError}
            </p>
          )}
          {logs.isError && (
            <p className="mb-2 rounded-md border border-destructive/40 bg-destructive/10 px-2 py-1.5 text-xs text-destructive">
              Failed to list logs
              {logs.error instanceof Error ? `: ${logs.error.message}` : ""}
            </p>
          )}
          {(logs.data?.length ?? 0) > 0 && (
            <label className="mb-2 flex items-center gap-2 px-2 text-xs text-muted-foreground">
              <input
                type="checkbox"
                className="size-4 rounded border-input"
                checked={allChecked}
                ref={(el) => {
                  if (el) el.indeterminate = someChecked;
                }}
                disabled={busy}
                onChange={toggleAll}
              />
              Select all
            </label>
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
                    {activePath
                      ? activePath === "console"
                        ? "Live server output"
                        : activePath
                      : "Streaming…"}
                  </div>
                </button>
              </li>
            )}
            {(logs.data ?? []).map((l) => {
              const active = isActiveLog(l.name);
              const isChecked = checked.has(l.name);
              return (
                <li
                  key={l.name}
                  className={`group flex items-start gap-1 rounded ${
                    !showingLive && viewed === l.name ? "bg-accent" : ""
                  }`}
                >
                  <input
                    type="checkbox"
                    className="mt-2 ml-2 size-4 shrink-0 rounded border-input"
                    checked={isChecked}
                    disabled={busy}
                    onChange={() => toggleOne(l.name)}
                    aria-label={`Select ${l.name}`}
                  />
                  <button
                    type="button"
                    className="min-w-0 flex-1 px-1 py-1 text-left hover:bg-accent/80"
                    onClick={() => loadArchived(l.name)}
                  >
                    <div className="truncate font-medium">{l.name}</div>
                    <div className="text-xs text-muted-foreground">
                      {formatDate(l.modTime)} · {(l.size / 1024).toFixed(1)} KB
                      {active ? " · active" : ""}
                    </div>
                  </button>
                  <div className="flex shrink-0 gap-0.5 py-1 pr-1 opacity-70 group-hover:opacity-100">
                    <Button
                      size="sm"
                      variant="ghost"
                      className="size-7 p-0"
                      title="Download"
                      disabled={busy}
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
                        active ? "Stop the server to delete the active log" : "Delete"
                      }
                      disabled={busy || active}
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
              {showingLive ? "Live tail" : viewed ? viewed : "Log viewer"}
            </CardTitle>
            {showingLive && activePath && (
              <CardDescription className="truncate text-xs">
                {activePath === "console" ? "Live server output" : activePath}
              </CardDescription>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              size="sm"
              variant="outline"
              disabled={busy || (!showingLive && !viewed)}
              onClick={() => {
                setLogError("");
                download.mutate(showingLive ? null : viewed);
              }}
            >
              <Download className="size-3.5" />
              {showingLive ? "Save live buffer" : "Download"}
            </Button>
            {!showingLive && viewed && (
              <Button
                size="sm"
                variant="outline"
                disabled={busy || isActiveLog(viewed)}
                onClick={async () => {
                  const ok = await confirm({
                    title: `Delete ${viewed}?`,
                    confirmLabel: "Delete log",
                    destructive: true,
                  });
                  if (ok) remove.mutate(viewed);
                }}
              >
                <Trash2 className="size-3.5" />
                Delete
              </Button>
            )}
          </div>
        </CardHeader>
        <CardContent>
          <LogPane
            live={showingLive}
            liveText={text}
            file={file}
            fileName={viewed}
            onSearchFile={
              viewed ? (query) => api.searchServerLog(serverId, viewed, query) : undefined
            }
          />
        </CardContent>
      </Card>
      </div>
    </div>
  );
}
