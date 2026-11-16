import type { ComponentType, ReactNode } from "react";
import { Link } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import {
  AlertTriangle,
  ArrowRight,
  Boxes,
  CheckCircle2,
  Download,
  GitBranch,
  HardDrive,
  OctagonAlert,
  Package,
  RotateCcw,
  Server,
  ShieldAlert,
  Snowflake,
  Users,
} from "lucide-react";
import { api } from "@/lib/api";
import type { GameServer, ServerStatus, ServerStatusSnapshot } from "@/lib/types";
import { cn, formatDuration, formatSize } from "@/lib/utils";
import { permissionsOf, useSession } from "@/hooks/useSession";
import { useDownloads } from "@/hooks/useDownloads";
import { useProblems } from "@/hooks/useProblems";
import { useServers } from "@/hooks/useServers";
import { PageHeader } from "@/components/PageHeader";
import { QueryError } from "@/components/QueryError";
import { driftSummary } from "@/components/RestartControls";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

type Icon = ComponentType<{ className?: string }>;

function statusVariant(status: ServerStatus) {
  switch (status) {
    case "running":
      return "success";
    case "starting":
    case "stopping":
      return "secondary";
    case "unknown":
      return "destructive";
    default:
      return "outline";
  }
}

/** A point in time today as a clock time, on another day with its date. */
function at(unixSeconds: number): string {
  const d = new Date(unixSeconds * 1000);
  const time = d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  return d.toDateString() === new Date().toDateString()
    ? time
    : `${d.toLocaleDateString(undefined, { weekday: "short" })} ${time}`;
}

/** One thing that wants the admin's eye, with where to go about it. */
interface Attention {
  key: string;
  icon: Icon;
  /** Errors read as such; the rest are things to get round to. */
  serious?: boolean;
  what: ReactNode;
  detail?: string;
  to: string;
  go: string;
}

function StatTile({
  label,
  value,
  hint,
  icon: TileIcon,
  tone,
}: {
  label: string;
  value: string;
  hint: string;
  icon: Icon;
  tone?: "good" | "warn" | "bad";
}) {
  return (
    <div
      className={cn(
        "rounded-lg border border-border bg-card px-4 py-3",
        tone === "warn" && "border-warning/30",
        tone === "bad" && "border-destructive/40",
      )}
    >
      <div className="flex items-center justify-between gap-2">
        <span className="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">
          {label}
        </span>
        <TileIcon
          className={cn(
            "size-3.5",
            tone === "bad"
              ? "text-destructive"
              : tone === "warn"
                ? "text-warning"
                : tone === "good"
                  ? "text-success"
                  : "text-muted-foreground",
          )}
        />
      </div>
      <p className="mt-1.5 text-2xl font-semibold tracking-tight tabular-nums">{value}</p>
      <p className="text-xs text-muted-foreground">{hint}</p>
    </div>
  );
}

/** What a running server is doing, in a few words, from what its add-on reports. */
function doing(live: ServerStatusSnapshot | undefined, running: boolean): string {
  if (!running) return "";
  const agent = live?.agent;
  if (!agent) return "";
  switch (agent.state) {
    case "playing":
      return `${agent.mission || "a mission"}, ${agent.fps.toFixed(0)} fps`;
    case "frozen":
      return `${agent.mission || "a mission"}, not ticking`;
    case "connected":
      return "no mission running";
    case "waiting":
      return "add-on not reported in yet";
    default:
      return "";
  }
}

function ServerRow({ srv, live }: { srv: GameServer; live?: ServerStatusSnapshot }) {
  const status = live?.status ?? srv.status;
  const running = status === "running" || status === "starting";
  const frozen = running && live?.agent?.state === "frozen";
  const next = live?.adhocRestartAt || live?.nextRestartAt;
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2.5">
      <Link to={`/servers/${srv.id}`} className="min-w-0 max-w-full truncate font-medium hover:underline">
        {srv.name}
      </Link>
      <Badge variant={statusVariant(status)}>{status}</Badge>
      {frozen && (
        <Badge variant="destructive">
          <Snowflake className="size-3" /> frozen
        </Badge>
      )}
      {running && live?.restartNeeded && (
        <Badge variant="warning" title={driftSummary(live.drift)}>
          <RotateCcw className="size-3" /> restart needed
        </Badge>
      )}
      {live?.gaveUp && !running && <Badge variant="destructive">gave up restarting</Badge>}
      {running && live?.players != null && (
        <span className="flex items-center gap-1 text-xs text-muted-foreground">
          <Users className="size-3" />
          {live.players} player{live.players === 1 ? "" : "s"}
        </span>
      )}
      <span className="min-w-0 truncate text-xs text-muted-foreground">{doing(live, running)}</span>
      <span className="ml-auto flex shrink-0 gap-3 text-xs text-muted-foreground">
        {running && live?.uptime ? <span>up {formatDuration(live.uptime)}</span> : null}
        {running && live?.restartWhenEmpty && <span>restarts when empty</span>}
        {running && next ? <span>restarts {at(next)}</span> : null}
        {!running && live?.retryAt ? <span>next try {at(live.retryAt)}</span> : null}
      </span>
    </li>
  );
}

/**
 * The start page: what needs attention, how every server is doing, and how
 * full the disk is. It is put together from what the app already keeps up to
 * date (the live status, the problems inbox, the download queue), so it asks
 * the server for little of its own, and for nothing that holds a secret.
 */
export function Dashboard() {
  const { data: session } = useSession();
  const perms = permissionsOf(session);
  const { snapshot, statusFor } = useServers();
  const problems = useProblems();
  const downloads = useDownloads();

  const servers = useQuery({
    queryKey: ["servers"],
    queryFn: () => api.getServers(),
    enabled: perms.canAccessServers,
  });
  const disk = useQuery({
    queryKey: ["disk"],
    queryFn: () => api.getDisk(),
    enabled: perms.hasAnyAccess,
    refetchInterval: 60_000,
  });
  const mods = useQuery({
    queryKey: ["mods", "all"],
    queryFn: () => api.getMods(),
    enabled: perms.canManageMods,
  });
  const branches = useQuery({
    queryKey: ["branches"],
    queryFn: () => api.getBranches(),
    enabled: perms.canManageBranches,
  });

  if (!perms.hasAnyAccess) {
    return (
      <div className="flex flex-col gap-6">
        <PageHeader
          title="Welcome"
          description={
            <>
              You are signed in
              {session?.user?.displayName ? ` as ${session.user.displayName}` : ""}.
            </>
          }
        />
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <ShieldAlert className="size-4 text-warning" />
              Waiting for access
            </CardTitle>
            <CardDescription>
              An administrator must grant you permissions before you can manage servers, mods, or
              branches.
            </CardDescription>
          </CardHeader>
        </Card>
      </div>
    );
  }

  const list = servers.data ?? [];
  const isRunning = (s: GameServer) => {
    const status = statusFor(s.id)?.status ?? s.status;
    return status === "running" || status === "starting";
  };
  const running = list.filter(isRunning);
  const counted = running.filter((s) => statusFor(s.id)?.players != null);
  const players = counted.reduce((sum, s) => sum + (statusFor(s.id)?.players ?? 0), 0);

  // --- what needs attention, most pressing first -------------------------
  const attention: Attention[] = [];
  const open = problems.problems.filter((p) => !p.resolvedAt);
  const errors = open.filter((p) => p.severity === "error");
  for (const p of [...errors, ...open.filter((p) => p.severity !== "error")].slice(0, 6)) {
    attention.push({
      key: `problem-${p.id}`,
      icon: p.severity === "error" ? OctagonAlert : AlertTriangle,
      serious: p.severity === "error",
      what: p.title,
      detail: p.subjectName || undefined,
      to: "/problems",
      go: "Open problems",
    });
  }
  if (open.length > 6) {
    attention.push({
      key: "problems-more",
      icon: AlertTriangle,
      what: `${open.length - 6} more open problem${open.length - 6 === 1 ? "" : "s"}`,
      to: "/problems",
      go: "Open problems",
    });
  }
  // A frozen server has a problem of its own in the list above; a server
  // that needs a restart has none, because nothing is wrong with it yet.
  for (const s of running) {
    const live = statusFor(s.id);
    if (live?.restartNeeded) {
      attention.push({
        key: `restart-${s.id}`,
        icon: RotateCcw,
        what: `${s.name} needs a restart`,
        detail: driftSummary(live.drift) || undefined,
        to: `/servers/${s.id}`,
        go: "Open server",
      });
    }
  }
  const outdatedMods = (mods.data ?? []).filter((m) => m.downloaded && m.updateAvailable).length;
  if (outdatedMods > 0) {
    attention.push({
      key: "mods-outdated",
      icon: Package,
      what: `${outdatedMods} mod${outdatedMods === 1 ? " has" : "s have"} an update on the Workshop`,
      to: "/mods",
      go: "Open mods",
    });
  }
  const outdatedBranches = (branches.data ?? []).filter((b) => b.installed && b.updateAvailable);
  if (outdatedBranches.length > 0) {
    attention.push({
      key: "branches-outdated",
      icon: GitBranch,
      what:
        outdatedBranches.length === 1
          ? `The branch ${outdatedBranches[0].name} has a game update`
          : `${outdatedBranches.length} branches have a game update`,
      to: "/branches",
      go: "Open branches",
    });
  }
  if (perms.canManageMods && downloads.snapshot.paused) {
    attention.push({
      key: "downloads-paused",
      icon: Download,
      serious: true,
      what: "Downloads are paused",
      detail: downloads.snapshot.paused,
      to: "/mods",
      go: "Open mods",
    });
  } else if (perms.canManageMods && downloads.snapshot.failed > 0) {
    attention.push({
      key: "downloads-failed",
      icon: Download,
      serious: true,
      what: `${downloads.snapshot.failed} download${downloads.snapshot.failed === 1 ? "" : "s"} failed`,
      to: "/mods",
      go: "Open mods",
    });
  }

  const d = disk.data;
  const diskLow = !!d && d.warnBytes > 0 && d.freeBytes < d.warnBytes;
  const diskNoRoom = !!d && d.reserveBytes > 0 && d.freeBytes < d.reserveBytes;

  // The live status covers only what this user may see, and is quiet about why.
  const liveKnown = snapshot.servers.length > 0 || list.length === 0;

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Dashboard" description="What needs attention, and how every server is doing." />

      {servers.isError && (
        <QueryError
          what="servers"
          error={servers.error}
          onRetry={() => servers.refetch()}
          retrying={servers.isFetching}
        />
      )}

      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {perms.canAccessServers && (
          <StatTile
            label="Servers running"
            value={`${running.length} of ${list.length}`}
            hint={list.length ? (running.length === list.length ? "All of them" : `${list.length - running.length} stopped`) : "None set up yet"}
            icon={Server}
            tone={running.length > 0 ? "good" : undefined}
          />
        )}
        {perms.canAccessServers && (
          <StatTile
            label="Players online"
            value={counted.length > 0 ? String(players) : "—"}
            hint={
              running.length === 0
                ? "No server is running"
                : counted.length === running.length
                  ? `On ${running.length} server${running.length === 1 ? "" : "s"}`
                  : counted.length === 0
                    ? "Not known: no server's add-on is reporting"
                    : `Counted on ${counted.length} of ${running.length} running servers`
            }
            icon={Users}
          />
        )}
        <StatTile
          label="Open problems"
          value={String(open.length)}
          hint={
            open.length === 0
              ? "Nothing in the inbox"
              : errors.length > 0
                ? `${errors.length} error${errors.length === 1 ? "" : "s"}`
                : "Warnings only"
          }
          icon={open.length === 0 ? CheckCircle2 : errors.length > 0 ? OctagonAlert : AlertTriangle}
          tone={open.length === 0 ? "good" : errors.length > 0 ? "bad" : "warn"}
        />
        <StatTile
          label="Disk free"
          value={d ? formatSize(d.freeBytes) : "—"}
          hint={
            !d
              ? disk.isError
                ? "Could not be read"
                : "Reading…"
              : diskNoRoom
                ? "Too little for downloads and installs"
                : diskLow
                  ? `Below the warning level of ${formatSize(d.warnBytes)}`
                  : `of ${formatSize(d.totalBytes)}`
          }
          icon={HardDrive}
          tone={diskNoRoom ? "bad" : diskLow ? "warn" : undefined}
        />
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            {attention.length === 0 ? (
              <CheckCircle2 className="size-4 text-success" />
            ) : (
              <AlertTriangle className="size-4 text-warning" />
            )}
            Needs attention
          </CardTitle>
          <CardDescription>
            Open problems, servers running on files that have changed since they started, updates
            that are waiting, and downloads that did not finish.
          </CardDescription>
        </CardHeader>
        <CardContent>
          {attention.length === 0 ? (
            <p className="text-sm text-muted-foreground">Nothing needs attention.</p>
          ) : (
            <ul className="flex flex-col divide-y divide-border">
              {attention.map((a) => {
                const AttentionIcon = a.icon;
                return (
                  <li key={a.key} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2.5 text-sm">
                    <AttentionIcon
                      className={cn("size-4 shrink-0", a.serious ? "text-destructive" : "text-warning")}
                    />
                    <span className="min-w-0 font-medium">{a.what}</span>
                    {a.detail && (
                      <span className="min-w-0 truncate text-xs text-muted-foreground">{a.detail}</span>
                    )}
                    <Button asChild variant="ghost" size="sm" className="ml-auto">
                      <Link to={a.to}>
                        {a.go} <ArrowRight />
                      </Link>
                    </Button>
                  </li>
                );
              })}
            </ul>
          )}
        </CardContent>
      </Card>

      {perms.canAccessServers && (
        <Card>
          <CardHeader className="flex-row items-center justify-between space-y-0">
            <div>
              <CardTitle className="flex items-center gap-2 text-base">
                <Server className="size-4 text-muted-foreground" />
                Servers
              </CardTitle>
              <CardDescription>
                {liveKnown
                  ? "Players, mission and frame rate come from each server's add-on."
                  : "Waiting for the live status."}
              </CardDescription>
            </div>
            <Button asChild variant="ghost" size="sm">
              <Link to="/servers">All servers</Link>
            </Button>
          </CardHeader>
          <CardContent>
            {list.length === 0 ? (
              <p className="text-sm text-muted-foreground">
                No servers yet.{" "}
                {perms.canManageBranches ? "Install a branch first, then create one." : "A full admin creates them."}
              </p>
            ) : (
              <ul className="flex flex-col divide-y divide-border text-sm">
                {list.map((s) => (
                  <ServerRow key={s.id} srv={s} live={statusFor(s.id)} />
                ))}
              </ul>
            )}
          </CardContent>
        </Card>
      )}

      {d && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <HardDrive className="size-4 text-muted-foreground" />
              Storage
            </CardTitle>
            <CardDescription>
              The disk that holds Ideal's data: {formatSize(d.freeBytes)} free of {formatSize(d.totalBytes)}.
            </CardDescription>
          </CardHeader>
          <CardContent className="grid gap-3 text-sm sm:grid-cols-3">
            <div>
              <p className="text-xs text-muted-foreground">Downloaded mods</p>
              <p className="font-medium tabular-nums">
                {formatSize(d.modsBytes)} <span className="font-normal text-muted-foreground">in {d.modsCount}</span>
              </p>
            </div>
            <div>
              <p className="text-xs text-muted-foreground">Installed branches</p>
              <p className="font-medium tabular-nums">
                {formatSize(d.branchesBytes)}{" "}
                <span className="font-normal text-muted-foreground">in {d.branchesCount}</span>
              </p>
            </div>
            <div>
              <p className="text-xs text-muted-foreground">Kept free by downloads</p>
              <p className="font-medium tabular-nums">
                {d.reserveBytes > 0 ? formatSize(d.reserveBytes) : "nothing"}
              </p>
            </div>
          </CardContent>
        </Card>
      )}

      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {perms.canAccessServers && (
          <Shortcut to="/servers" icon={Server} title="Servers" text="Start, stop and set up servers." />
        )}
        {perms.canManageMods && (
          <Shortcut to="/mods" icon={Package} title="Mods" text="Add, update and download Workshop mods." />
        )}
        {perms.canManageMods && (
          <Shortcut to="/modsets" icon={Boxes} title="Modsets" text="Import and re-import launcher presets." />
        )}
        {perms.canManageBranches && (
          <Shortcut to="/branches" icon={GitBranch} title="Branches" text="Install and update the game server itself." />
        )}
      </div>
    </div>
  );
}

function Shortcut({ to, icon: ShortcutIcon, title, text }: { to: string; icon: Icon; title: string; text: string }) {
  return (
    <Link
      to={to}
      className="flex flex-col gap-1 rounded-lg border border-border bg-card px-4 py-3 transition-colors hover:bg-accent"
    >
      <span className="flex items-center gap-2 text-sm font-medium">
        <ShortcutIcon className="size-4 text-muted-foreground" />
        {title}
        <ArrowRight className="ml-auto size-4 text-muted-foreground" />
      </span>
      <span className="text-xs text-muted-foreground">{text}</span>
    </Link>
  );
}
