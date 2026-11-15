import { useEffect, useState } from "react";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Loader2, Search, ShieldCheck } from "lucide-react";
import { api } from "@/lib/api";
import type { PlayerSession, ServerStatusSnapshot } from "@/lib/types";
import { formatDuration } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { QueryError } from "@/components/QueryError";
import { PlayerActions } from "./AgentControls";

/** How a stay ended, in words. */
const ENDED: Record<string, { label: string; title?: string }> = {
  left: { label: "left" },
  kicked: { label: "kicked" },
  banned: { label: "banned" },
  server_stopped: { label: "server stopped" },
  unseen: {
    label: "not seen leaving",
    title:
      "Ideal did not see them go: it was not running, or the server's add-on was not connected. The time is when Ideal noticed.",
  },
};

function when(unixSeconds: number): string {
  return new Date(unixSeconds * 1000).toLocaleString(undefined, {
    dateStyle: "medium",
    timeStyle: "short",
  });
}

/** Why there is no list of connected players, when there is none. */
function noListReason(live?: ServerStatusSnapshot): string | null {
  if (!live || (live.status !== "running" && live.status !== "starting")) {
    return "The server is not running.";
  }
  const agent = live.agent;
  if (!agent) return "Waiting for the server's status.";
  switch (agent.state) {
    case "off":
    case "unavailable":
      return (
        (agent.reason ?? "The server add-on is not in use on this server.") +
        " Without it Ideal cannot see who is connected."
      );
    case "waiting":
      return "The server's add-on has not reported in yet. A modded server can take a few minutes to load.";
    default:
      return null;
  }
}

function ConnectedNow({ serverId, live }: { serverId: number; live?: ServerStatusSnapshot }) {
  const agent = live?.agent;
  const reporting =
    agent?.state === "playing" || agent?.state === "connected" || agent?.state === "frozen";
  const list = useQuery({
    queryKey: ["serverPlayers", serverId],
    queryFn: () => api.getServerPlayers(serverId),
    enabled: reporting,
    refetchInterval: reporting ? 10_000 : false,
  });
  // The count in the live status changes the moment someone joins or leaves.
  const count = agent?.players;
  useEffect(() => {
    if (reporting) list.refetch();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [count, reporting]);

  const why = noListReason(live);
  const everyone = list.data?.players ?? [];
  const players = everyone.filter((p) => !p.headless);
  const headless = everyone.length - players.length;
  const now = Date.now() / 1000;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">
          Connected now{reporting && !list.isLoading ? `: ${players.length}` : ""}
        </CardTitle>
        <CardDescription>
          Everyone connected to the server, in a slot or still in the lobby, as its add-on reports
          it.
          {headless > 0 && ` Not listed: ${headless} headless client${headless === 1 ? "" : "s"}.`}
        </CardDescription>
      </CardHeader>
      <CardContent className="text-sm">
        {why ? (
          <p className="text-muted-foreground">{why}</p>
        ) : list.isLoading ? (
          <Loader2 className="size-5 animate-spin text-muted-foreground" />
        ) : list.isError ? (
          <QueryError
            what="the connected players"
            error={list.error}
            onRetry={() => list.refetch()}
            retrying={list.isFetching}
          />
        ) : players.length === 0 ? (
          <p className="text-muted-foreground">Nobody is connected.</p>
        ) : (
          <>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Name</TableHead>
                  <TableHead>Steam ID</TableHead>
                  <TableHead>Connected for</TableHead>
                  <TableHead className="text-right">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {players.map((p) => (
                  <TableRow key={p.uid}>
                    <TableCell>
                      <span className="flex items-center gap-2">
                        <span className="truncate" title={p.name}>
                          {p.name}
                        </span>
                        {p.admin > 0 && (
                          <Badge
                            variant="info"
                            title={p.admin === 2 ? "Logged in as admin" : "Voted in as admin"}
                          >
                            <ShieldCheck className="size-3" /> admin
                          </Badge>
                        )}
                      </span>
                    </TableCell>
                    <TableCell className="font-mono text-xs">{p.uid}</TableCell>
                    <TableCell className="tabular-nums">
                      {p.since ? formatDuration(now - p.since) : "—"}
                    </TableCell>
                    <TableCell className="text-right">
                      {agent?.state === "playing" && (
                        <span className="inline-flex">
                          <PlayerActions serverId={serverId} player={p} onDone={() => list.refetch()} />
                        </span>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            {agent?.state !== "playing" && (
              <p className="mt-2 text-xs text-muted-foreground">
                Kick and ban work while a mission is running: that is when the add-on can take
                commands.
              </p>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}

function PlayerLog({ serverId }: { serverId: number }) {
  const [typed, setTyped] = useState("");
  const [search, setSearch] = useState("");
  // Search as they type, but not on every key.
  useEffect(() => {
    const t = setTimeout(() => setSearch(typed.trim()), 300);
    return () => clearTimeout(t);
  }, [typed]);

  const log = useInfiniteQuery({
    queryKey: ["playerLog", serverId, search],
    queryFn: ({ pageParam }) => api.getPlayerLog(serverId, { before: pageParam, q: search }),
    initialPageParam: 0,
    getNextPageParam: (last) =>
      last.more && last.sessions.length > 0 ? last.sessions[last.sessions.length - 1].id : undefined,
    refetchInterval: 30_000,
  });

  const sessions: PlayerSession[] = log.data?.pages.flatMap((p) => p.sessions) ?? [];
  const keptDays = log.data?.pages[0]?.keptDays;
  const now = Date.now() / 1000;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">Player log</CardTitle>
        <CardDescription>
          Who was on this server and when, newest first.
          {keptDays ? ` Entries are kept for ${keptDays} days after the player left; ` : " "}
          {keptDays ? "a full admin sets that under Settings → Problem checks." : ""} The log is
          written from what the server add-on reports, so it has nothing from before the add-on, or
          from times it was switched off.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3 text-sm">
        <div className="relative max-w-sm">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            className="pl-8"
            value={typed}
            placeholder="Name, or the start of a Steam ID"
            aria-label="Search the player log"
            onChange={(e) => setTyped(e.target.value)}
          />
        </div>
        {log.isLoading ? (
          <Loader2 className="size-5 animate-spin text-muted-foreground" />
        ) : log.isError ? (
          <QueryError
            what="the player log"
            error={log.error}
            onRetry={() => log.refetch()}
            retrying={log.isFetching}
          />
        ) : sessions.length === 0 ? (
          <p className="text-muted-foreground">
            {search ? "Nobody in the log matches that." : "The log is empty."}
          </p>
        ) : (
          <>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Name</TableHead>
                  <TableHead>Steam ID</TableHead>
                  <TableHead>Joined</TableHead>
                  <TableHead>Stayed</TableHead>
                  <TableHead>Mission when joining</TableHead>
                  <TableHead>Ended</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {sessions.map((s) => {
                  const ended = ENDED[s.reason];
                  return (
                    <TableRow key={s.id}>
                      <TableCell className="max-w-48 truncate" title={s.name}>
                        {s.name}
                      </TableCell>
                      <TableCell className="font-mono text-xs">{s.uid}</TableCell>
                      <TableCell className="whitespace-nowrap">{when(s.joinedAt)}</TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums">
                        {formatDuration((s.leftAt || now) - s.joinedAt)}
                      </TableCell>
                      <TableCell className="max-w-48 truncate" title={s.mission}>
                        {s.mission || "—"}
                      </TableCell>
                      <TableCell>
                        {s.leftAt === 0 ? (
                          <Badge variant="success">connected</Badge>
                        ) : (
                          <span title={ended?.title}>{ended?.label ?? s.reason}</span>
                        )}
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
            {log.hasNextPage && (
              <div>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={log.isFetchingNextPage}
                  onClick={() => log.fetchNextPage()}
                >
                  {log.isFetchingNextPage && <Loader2 className="animate-spin" />}
                  Show older entries
                </Button>
              </div>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}

/** Who is on the server now, with kick and ban, and the log of who was. */
export function PlayersTab({ serverId, live }: { serverId: number; live?: ServerStatusSnapshot }) {
  return (
    <div className="flex flex-col gap-4">
      <ConnectedNow serverId={serverId} live={live} />
      <PlayerLog serverId={serverId} />
    </div>
  );
}
