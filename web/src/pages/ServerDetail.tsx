import { lazy, Suspense, useEffect, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, Clock, Copy, Loader2, Play, RotateCcw, Square, Trash2 } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { patchServerStatus, useServers } from "@/hooks/useServers";
import { permissionsOf, useSession } from "@/hooks/useSession";
import { QueryError } from "@/components/QueryError";
import { useConfirm } from "@/components/ui/confirm";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useToast } from "@/components/ui/toast";
import { AutomationTab } from "@/components/AutomationTab";
import { RestartBanner, RestartLaterDialog } from "@/components/RestartControls";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import type { GameServer, ServerStatusSnapshot } from "@/lib/types";
import { OverviewTab } from "./server/OverviewTab";
import { ModsTab } from "./server/ModsTab";
import { KeysTab } from "./server/KeysTab";
import { ConfigTab } from "./server/ConfigTab";
import { LogsTab } from "./server/LogsTab";
import { HeadlessTab } from "./server/HeadlessTab";
import { MissionsTab } from "./server/MissionsTab";
import { PlayersTab } from "./server/PlayersTab";
import { ConsoleTab } from "./server/ConsoleTab";

// The charts bring a library the other tabs do not need; it is fetched when
// the tab is first opened.
const MetricsTab = lazy(() => import("./server/MetricsTab"));

type Tab =
  | "overview"
  | "players"
  | "metrics"
  | "mods"
  | "keys"
  | "config"
  | "logs"
  | "headless"
  | "missions"
  | "automation"
  | "console";

function DuplicateServerDialog({
  server,
  open,
  onOpenChange,
  onDuplicated,
}: {
  server: GameServer;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDuplicated: (newId: number) => void;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [name, setName] = useState("");

  useEffect(() => {
    if (open) setName(`${server.name} (copy)`);
  }, [open, server.name]);

  const duplicate = useMutation({
    mutationFn: () => api.duplicateServer(server.id, name.trim()),
    onSuccess: (res) => {
      queryClient.invalidateQueries({ queryKey: ["servers"] });
      toast.success(`Created ${res.name} on :${res.gamePort} / steam :${res.steamPort}`);
      onOpenChange(false);
      onDuplicated(res.id);
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!duplicate.isPending) onOpenChange(o);
        if (!o) duplicate.reset();
      }}
    >
      <DialogContent>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (name.trim()) duplicate.mutate();
          }}
        >
          <DialogHeader>
            <DialogTitle>Duplicate server</DialogTitle>
            <DialogDescription>
              Creates an independent copy of <strong>{server.name}</strong>: settings, mods,
              keys, configs, profiles, missions and headless clients. Ports are assigned
              automatically so both can run at once. The original is not changed.
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-1">
            <Label htmlFor="duplicate-name">Name</Label>
            <Input
              id="duplicate-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              autoFocus
            />
            <p className="text-xs text-muted-foreground">
              Also used as the hostname in the copy&apos;s server.cfg.
            </p>
          </div>
          {duplicate.isError && (
            <p className="text-sm text-destructive">
              {duplicate.error instanceof Error ? duplicate.error.message : "Duplicate failed"}
            </p>
          )}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={duplicate.isPending}
              onClick={() => onOpenChange(false)}
            >
              Cancel
            </Button>
            <Button type="submit" disabled={duplicate.isPending || !name.trim()}>
              {duplicate.isPending ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <Copy className="size-3.5" />
              )}
              Duplicate
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** Counts down to the next automatic restart attempt. */
function RetryCountdown({ at }: { at: number }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  const seconds = Math.max(0, Math.ceil(at - now / 1000));
  return <Badge variant="secondary">restarting in {seconds}s</Badge>;
}

/** What automation is doing, or won't do, for this server. */
function AutomationBadges({
  live,
  status,
}: {
  live?: ServerStatusSnapshot;
  status: string;
}) {
  if (!live) return null;
  return (
    <>
      {live.retryAt ? <RetryCountdown at={live.retryAt} /> : null}
      {live.gaveUp ? (
        <Badge variant="destructive" title="Too many failures in a row. It stays off until someone starts it.">
          gave up restarting
        </Badge>
      ) : null}
      {live.userStopped && live.autostart && status === "stopped" ? (
        <Badge variant="outline" title="Stopped on purpose, so it won't start when Ideal launches until someone starts it.">
          won't start on launch
        </Badge>
      ) : null}
      {live.nextRestartAt && status === "running" && !live.paused ? (
        <Badge variant="outline" title="Next planned restart">
          restart {new Date(live.nextRestartAt * 1000).toLocaleString([], {
            weekday: "short",
            hour: "2-digit",
            minute: "2-digit",
          })}
        </Badge>
      ) : null}
      {live.paused ? (
        <Badge variant="outline" title="All automation is paused in Settings.">
          automation paused
        </Badge>
      ) : null}
      {live.agent?.state === "frozen" ? (
        <Badge variant="destructive" title="A mission runs, but the game loop has stopped giving signs of life">
          frozen
        </Badge>
      ) : null}
      {live.players !== undefined ? (
        <Badge variant="outline" title="Players connected, as the server add-on reports">
          {live.players} player{live.players === 1 ? "" : "s"}
        </Badge>
      ) : null}
    </>
  );
}

const TABS: { id: Tab; label: string; fullAdminOnly?: boolean }[] = [
  { id: "overview", label: "Overview" },
  { id: "players", label: "Players" },
  { id: "metrics", label: "History" },
  { id: "mods", label: "Mods" },
  { id: "keys", label: "Keys" },
  { id: "config", label: "Config" },
  { id: "logs", label: "Logs" },
  { id: "headless", label: "Headless Clients" },
  { id: "missions", label: "Missions" },
  { id: "automation", label: "Automation" },
  // Running code on the server: the route refuses everyone else, too.
  { id: "console", label: "Console", fullAdminOnly: true },
];

function parseTab(value: string | null): Tab {
  return TABS.find((t) => t.id === value)?.id ?? "overview";
}

export function ServerDetail() {
  const { id } = useParams<{ id: string }>();
  const serverId = parseInt(id ?? "0", 10);
  // Keyed by the server, so going from one server's page to another's starts
  // with fresh forms instead of carrying the first server's values over.
  return <ServerPage key={serverId} serverId={serverId} />;
}

function ServerPage({ serverId }: { serverId: number }) {
  const queryClient = useQueryClient();
  const { statusFor } = useServers();
  const { data: session } = useSession();
  const perms = permissionsOf(session);
  const navigate = useNavigate();
  const toast = useToast();
  const confirm = useConfirm();
  // The open tab is part of the address, so a reload or a shared link lands on it.
  const [searchParams, setSearchParams] = useSearchParams();
  const tab = parseTab(searchParams.get("tab"));
  const setTab = (next: Tab) => setSearchParams(next === "overview" ? {} : { tab: next });
  const [duplicateOpen, setDuplicateOpen] = useState(false);
  const [restartLaterOpen, setRestartLaterOpen] = useState(false);

  const server = useQuery({
    queryKey: ["servers", serverId],
    queryFn: () => api.getServer(serverId),
    enabled: serverId > 0,
    refetchInterval: (query) => {
      const s = query.state.data?.status;
      return s === "starting" || s === "stopping" ? 2000 : false;
    },
  });

  const live = statusFor(serverId);
  const status = server.data?.status ?? live?.status ?? "stopped";
  const isRunning = status === "running" || status === "starting";
  const isStopping = status === "stopping";

  const [actionError, setActionError] = useState("");

  const start = useMutation({
    mutationFn: () => api.startServer(serverId),
    onMutate: () => {
      setActionError("");
      patchServerStatus(queryClient, serverId, "starting");
    },
    onSuccess: () => {
      setActionError("");
      patchServerStatus(queryClient, serverId, "running");
      queryClient.invalidateQueries({ queryKey: ["servers", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers"] });
    },
    onError: (err) => {
      setActionError(err instanceof Error ? err.message : "Start failed");
      queryClient.invalidateQueries({ queryKey: ["servers", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers"] });
    },
  });
  const stop = useMutation({
    mutationFn: () => api.stopServer(serverId),
    onMutate: () => {
      setActionError("");
      patchServerStatus(queryClient, serverId, "stopping");
    },
    onSuccess: () => {
      setActionError("");
      patchServerStatus(queryClient, serverId, "stopped");
      queryClient.invalidateQueries({ queryKey: ["servers", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers"] });
    },
    onError: (err) => {
      setActionError(err instanceof Error ? err.message : "Stop failed");
      queryClient.invalidateQueries({ queryKey: ["servers", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers"] });
    },
  });
  const restart = useMutation({
    mutationFn: () => api.restartServer(serverId),
    onMutate: () => {
      setActionError("");
      patchServerStatus(queryClient, serverId, "stopping");
    },
    onSuccess: () => {
      setActionError("");
      patchServerStatus(queryClient, serverId, "running");
      queryClient.invalidateQueries({ queryKey: ["servers", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers"] });
    },
    onError: (err) => {
      setActionError(err instanceof Error ? err.message : "Restart failed");
      queryClient.invalidateQueries({ queryKey: ["servers", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers"] });
    },
  });
  const forceStop = useMutation({
    mutationFn: () => api.forceStopServer(serverId),
    onMutate: () => {
      setActionError("");
    },
    onSuccess: () => {
      setActionError("");
      patchServerStatus(queryClient, serverId, "stopped");
      queryClient.invalidateQueries({ queryKey: ["servers", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers"] });
    },
    onError: (err) => {
      setActionError(err instanceof Error ? err.message : "Force stop failed");
      queryClient.invalidateQueries({ queryKey: ["servers", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers"] });
    },
  });
  const del = useMutation({
    mutationFn: () => api.deleteServer(serverId),
    onSuccess: () => {
      toast.success("Server deleted", server.data?.name);
      queryClient.removeQueries({ queryKey: ["servers", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers"] });
      navigate("/servers");
    },
    onError: (err) => {
      setActionError(err instanceof Error ? err.message : "Delete failed");
    },
  });


  if (server.isLoading) {
    return (
      <div className="flex justify-center py-12">
        <Loader2 className="size-6 animate-spin" />
      </div>
    );
  }

  // A failed request is not the same as a server that does not exist.
  const notFound = server.error instanceof ApiError && server.error.status === 404;
  if (server.isError && !notFound) {
    return (
      <QueryError
        what="this server"
        error={server.error}
        onRetry={() => server.refetch()}
        retrying={server.isFetching}
      />
    );
  }

  if (!server.data) {
    return <p className="text-muted-foreground">Server not found.</p>;
  }

  const srv = server.data;

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center gap-3 rounded-lg border border-border bg-card px-3 py-3 sm:gap-4 sm:px-4">
        <Button variant="ghost" size="sm" asChild>
          <Link to="/servers">
            <ArrowLeft className="size-4" /> Servers
          </Link>
        </Button>
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-xl font-semibold tracking-tight sm:text-2xl">
            {srv.name}
          </h1>
          <p className="font-mono text-xs text-muted-foreground">
            :{srv.gamePort} / steam :{srv.steamPort} · {srv.slug}
          </p>
        </div>
        <Badge
          variant={
            status === "running"
              ? "success"
              : status === "unknown"
                ? "destructive"
                : status === "starting" || status === "stopping"
                  ? "secondary"
                  : "outline"
          }
        >
          {status}
        </Badge>
        <AutomationBadges live={live} status={status} />
        <div className="flex gap-2">
          {live?.retryAt && !isRunning && !isStopping ? (
            <Button
              size="sm"
              variant="outline"
              disabled={stop.isPending}
              title="Don't restart this server automatically; it stays off until someone starts it"
              onClick={() => stop.mutate()}
            >
              <Square className="size-3.5" /> Cancel restart
            </Button>
          ) : null}
          {isStopping ? (
            <Button
              size="sm"
              variant="destructive"
              disabled={forceStop.isPending}
              title="Skip the graceful shutdown and kill the server now"
              onClick={() => forceStop.mutate()}
            >
              <Square className="size-3.5" /> Force stop
            </Button>
          ) : (
            <Button
              size="sm"
              disabled={start.isPending || stop.isPending || restart.isPending}
              onClick={() => (isRunning ? stop.mutate() : start.mutate())}
            >
              {isRunning ? <Square className="size-3.5" /> : <Play className="size-3.5" />}
              {isRunning ? "Stop" : "Start"}
            </Button>
          )}
          <Button
            size="sm"
            variant="outline"
            disabled={restart.isPending || start.isPending || stop.isPending || isStopping}
            onClick={() => restart.mutate()}
          >
            <RotateCcw className="size-3.5" /> Restart
          </Button>
          {status === "running" && (
            <Button
              size="sm"
              variant="outline"
              title="Restart in a while with a warning to the players, or when the server is empty"
              onClick={() => setRestartLaterOpen(true)}
            >
              <Clock className="size-3.5" /> Later
            </Button>
          )}
          {perms.isFullAdmin && (
            <Button
              size="sm"
              variant="outline"
              title="Duplicate server"
              onClick={() => setDuplicateOpen(true)}
            >
              <Copy className="size-3.5" /> Duplicate
            </Button>
          )}
          {perms.isFullAdmin && (
            <Button
              size="sm"
              variant="destructive"
              disabled={isRunning || del.isPending}
              title="Delete server"
              aria-label="Delete server"
              onClick={async () => {
                const ok = await confirm({
                  title: `Delete server "${srv.name}"?`,
                  description:
                    "This removes the server from Ideal and deletes its instance folder, including configs, profiles, missions and logs.",
                  confirmLabel: "Delete server",
                  destructive: true,
                });
                if (ok) del.mutate();
              }}
            >
              <Trash2 className="size-3.5" />
            </Button>
          )}
        </div>
      </div>

      {perms.isFullAdmin && (
        <DuplicateServerDialog
          server={srv}
          open={duplicateOpen}
          onOpenChange={setDuplicateOpen}
          onDuplicated={(newId) => navigate(`/servers/${newId}`)}
        />
      )}

      {actionError && (
        <p className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          {actionError}
        </p>
      )}

      <RestartBanner
        serverId={serverId}
        live={live}
        onRestartNow={() => restart.mutate()}
        restartBusy={restart.isPending || start.isPending || stop.isPending || isStopping}
        onRestartLater={() => setRestartLaterOpen(true)}
      />
      <RestartLaterDialog
        serverId={serverId}
        live={live}
        open={restartLaterOpen}
        onOpenChange={setRestartLaterOpen}
      />

      <div className="flex flex-wrap gap-1 border-b border-border">
        {TABS.filter((t) => !t.fullAdminOnly || perms.isFullAdmin).map((t) => (
          <button
            key={t.id}
            type="button"
            aria-current={tab === t.id ? "page" : undefined}
            onClick={() => setTab(t.id)}
            className={`-mb-px border-b-2 px-3 py-2 text-sm font-medium transition-colors ${
              tab === t.id
                ? "border-foreground text-foreground"
                : "border-transparent text-muted-foreground hover:text-foreground"
            }`}
          >
            {t.label}
          </button>
        ))}
      </div>

      {tab === "overview" && (
        <OverviewTab serverId={serverId} srv={srv} isFullAdmin={perms.isFullAdmin} />
      )}
      {tab === "players" && <PlayersTab serverId={serverId} live={live} />}
      {tab === "metrics" && (
        <Suspense fallback={<Loader2 className="size-5 animate-spin text-muted-foreground" />}>
          <MetricsTab serverId={serverId} />
        </Suspense>
      )}
      {tab === "mods" && <ModsTab serverId={serverId} isFullAdmin={perms.isFullAdmin} />}
      {tab === "keys" && <KeysTab serverId={serverId} />}
      {tab === "config" && <ConfigTab serverId={serverId} serverStatus={status} />}
      {tab === "logs" && <LogsTab serverId={serverId} isRunning={isRunning} />}
      {tab === "headless" && (
        <HeadlessTab serverId={serverId} serverRunning={isRunning} />
      )}
      {tab === "missions" && <MissionsTab serverId={serverId} srv={srv} />}
      {tab === "automation" && <AutomationTab serverId={serverId} />}
      {tab === "console" && perms.isFullAdmin && <ConsoleTab serverId={serverId} live={live} />}
    </div>
  );
}
