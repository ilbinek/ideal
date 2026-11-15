import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2, ShieldCheck } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { AgentStatus, ServerStatusSnapshot } from "@/lib/types";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { QueryError } from "@/components/QueryError";
import { AgentControls, PlayerActions } from "./AgentControls";

const STATE: Record<AgentStatus["state"], { label: string; variant: "success" | "warning" | "destructive" | "secondary" | "outline" }> = {
  off: { label: "switched off", variant: "outline" },
  unavailable: { label: "not available", variant: "outline" },
  waiting: { label: "waiting for the add-on", variant: "secondary" },
  connected: { label: "connected, no mission", variant: "secondary" },
  playing: { label: "mission running", variant: "success" },
  frozen: { label: "frozen", variant: "destructive" },
};

/** What the state means, where the label alone does not say enough. */
function explain(agent: AgentStatus): string {
  switch (agent.state) {
    case "off":
    case "unavailable":
      return agent.reason ?? "";
    case "waiting":
      return "The server is running but its add-on has not reported in. A modded server can take a few minutes to load. If it never does, the server's RPT says why: look for lines starting with [IDEAL].";
    case "connected":
      return "The add-on is connected. No mission is running, so there is no game loop to watch.";
    case "frozen":
      return "A mission is running, but the game loop has stopped giving signs of life. The process is still there. Ideal does not restart it by itself.";
    default:
      return "";
  }
}

function since(unixSeconds?: number): string {
  if (!unixSeconds) return "";
  const minutes = Math.max(0, Math.floor((Date.now() / 1000 - unixSeconds) / 60));
  if (minutes < 60) return `${minutes} min`;
  return `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}

function Fact({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex flex-col">
      <span className="text-xs text-muted-foreground">{label}</span>
      <span className="font-medium tabular-nums">{value}</span>
    </div>
  );
}

/**
 * The server add-on for one server: whether it is on, what it reports while
 * the server runs, and who is connected.
 */
export function AgentCard({ serverId, live }: { serverId: number; live?: ServerStatusSnapshot }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const agent = live?.agent;
  const info = useQuery({
    queryKey: ["serverAgent", serverId],
    queryFn: () => api.getServerAgent(serverId),
    // The list of who is connected changes with the count in the live status.
    refetchInterval: agent && (agent.state === "playing" || agent.state === "connected") ? 15_000 : false,
  });

  const toggle = useMutation({
    mutationFn: (enabled: boolean) => api.setServerAgent(serverId, enabled),
    onSuccess: (res) => {
      queryClient.setQueryData(["serverAgent", serverId], (old: typeof info.data) =>
        old ? { ...old, enabled: res.enabled } : old,
      );
      queryClient.invalidateQueries({ queryKey: ["launch", serverId] });
      toast.success(
        res.enabled ? "Add-on switched on" : "Add-on switched off",
        "This takes effect when the server next starts.",
      );
    },
    onError: (e) =>
      toast.error("Could not change the add-on", e instanceof ApiError ? e.message : undefined),
  });

  const players = (info.data?.players ?? []).filter((p) => !p.headless);
  const reporting = agent?.state === "playing" || agent?.state === "connected" || agent?.state === "frozen";

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2 text-base">
          Server add-on
          {agent && <Badge variant={STATE[agent.state].variant}>{STATE[agent.state].label}</Badge>}
        </CardTitle>
        <CardDescription>
          A small add-on Ideal loads into the server, on the server only. Through it Ideal sees
          who is connected, the mission and the frame rate, notices a server whose game loop
          has frozen, and can talk to the players and steer the mission.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4 text-sm">
        {info.isLoading ? (
          <Loader2 className="size-5 animate-spin text-muted-foreground" />
        ) : info.isError || !info.data ? (
          <QueryError
            what="the add-on's settings"
            error={info.error}
            onRetry={() => info.refetch()}
            retrying={info.isFetching}
          />
        ) : (
          <>
            {!info.data.available ? (
              <p className="text-muted-foreground">
                {info.data.reason
                  ? info.data.reason.charAt(0).toUpperCase() + info.data.reason.slice(1) + "."
                  : "The add-on is not available."}
              </p>
            ) : (
              <label className="flex items-start gap-2">
                <input
                  type="checkbox"
                  className="mt-1"
                  checked={info.data.enabled}
                  disabled={toggle.isPending}
                  onChange={(e) => toggle.mutate(e.target.checked)}
                />
                <span>
                  <span className="font-medium">Load the add-on into this server</span>
                  <span className="block text-xs text-muted-foreground">
                    Changes take effect at the server's next start. Ideal also makes sure the
                    server's config has a serverCommandPassword, which the add-on needs for
                    admin commands.
                  </span>
                </span>
              </label>
            )}

            {agent && explain(agent) && (
              <p
                className={
                  agent.state === "frozen"
                    ? "rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2"
                    : "text-muted-foreground"
                }
              >
                {explain(agent)}
              </p>
            )}

            {agent && (agent.state === "playing" || agent.state === "frozen") && (
              <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                <Fact label="Mission" value={agent.mission || "—"} />
                <Fact label="Running for" value={since(agent.missionSince) || "—"} />
                <Fact
                  label="Server FPS"
                  value={agent.state === "frozen" ? "—" : `${agent.fps.toFixed(0)} (min ${agent.fpsMin.toFixed(0)})`}
                />
                <Fact label="AI and player units" value={String(agent.units)} />
              </div>
            )}

            {agent?.state === "playing" && <AgentControls serverId={serverId} />}

            {agent && reporting && (
              <div className="flex flex-col gap-1.5">
                <p className="font-medium">
                  Players connected: {agent.players}
                  {agent.headless > 0 && (
                    <span className="font-normal text-muted-foreground">
                      {" "}
                      (+ {agent.headless} headless client{agent.headless === 1 ? "" : "s"})
                    </span>
                  )}
                </p>
                {players.length > 0 && (
                  <ul className="max-h-48 overflow-y-auto rounded-md border border-border">
                    {players.map((p) => (
                      <li
                        key={p.uid}
                        className="flex items-center gap-2 border-b border-border px-3 py-1.5 last:border-b-0"
                      >
                        <span className="min-w-0 flex-1 truncate" title={p.name}>
                          {p.name}
                        </span>
                        {p.admin > 0 && (
                          <Badge variant="info" title={p.admin === 2 ? "Logged in as admin" : "Voted in as admin"}>
                            <ShieldCheck className="size-3" /> admin
                          </Badge>
                        )}
                        <span className="shrink-0 font-mono text-xs text-muted-foreground">{p.uid}</span>
                        {agent.state === "playing" && (
                          <PlayerActions serverId={serverId} player={p} onDone={() => info.refetch()} />
                        )}
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}
