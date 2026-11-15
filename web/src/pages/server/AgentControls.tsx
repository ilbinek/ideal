import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2, Lock, LockOpen, RotateCcw, Send } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { AgentPlayer } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { useConfirm } from "@/components/ui/confirm";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";

/** What a failed command's toast says: the server's own sentence when there is one. */
function reason(e: unknown): string | undefined {
  return e instanceof ApiError ? e.message : undefined;
}

/**
 * What an admin can have a running server do through its add-on: tell the
 * players something, lock the server, and steer the mission. The add-on takes
 * commands from inside a running mission, so this shows only while one runs.
 */
export function AgentControls({ serverId }: { serverId: number }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [message, setMessage] = useState("");
  const [mission, setMission] = useState("");

  const missions = useQuery({
    queryKey: ["missions", serverId],
    queryFn: () => api.listMissions(serverId),
  });
  const names = (missions.data ?? []).map((m) => m.name.replace(/\.pbo$/i, ""));

  const history = () => queryClient.invalidateQueries({ queryKey: ["servers", serverId, "events"] });

  const say = useMutation({
    mutationFn: (text: string) => api.agentSay(serverId, text),
    onSuccess: () => {
      setMessage("");
      history();
      toast.success("Message sent to the players");
    },
    onError: (e) => toast.error("The message was not sent", reason(e)),
  });

  const lock = useMutation({
    mutationFn: (locked: boolean) => (locked ? api.agentLock(serverId) : api.agentUnlock(serverId)),
    onSuccess: (_res, locked) => {
      history();
      toast.success(
        locked ? "Server locked" : "Server unlocked",
        locked ? "Nobody new can join until it is unlocked or restarted." : undefined,
      );
    },
    onError: (e) => toast.error("The server did not do that", reason(e)),
  });

  const steer = useMutation({
    mutationFn: (req: { action: "restart" | "reassign" | "select" | "change"; mission?: string }) =>
      api.agentMission(serverId, req.action, req.mission),
    onSuccess: (_res, req) => {
      history();
      toast.success(
        req.action === "restart"
          ? "Mission restarting"
          : req.action === "change"
            ? `Loading ${req.mission}`
            : req.action === "reassign"
              ? "Everyone is back at the role selection"
              : "Back at the mission selection",
      );
    },
    onError: (e) => toast.error("The server did not do that", reason(e)),
  });

  const busy = lock.isPending || steer.isPending;

  return (
    <div className="flex flex-col gap-3 rounded-md border border-border p-3">
      <form
        className="flex flex-col gap-1.5"
        onSubmit={(e) => {
          e.preventDefault();
          if (message.trim()) say.mutate(message);
        }}
      >
        <label htmlFor={`say-${serverId}`} className="font-medium">
          Message to the players
        </label>
        <div className="flex gap-2">
          <Input
            id={`say-${serverId}`}
            value={message}
            maxLength={300}
            placeholder="Shown in the chat of everyone in the mission"
            onChange={(e) => setMessage(e.target.value)}
          />
          <Button type="submit" disabled={say.isPending || !message.trim()}>
            {say.isPending ? <Loader2 className="animate-spin" /> : <Send />}
            Send
          </Button>
        </div>
      </form>

      <div className="flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" disabled={busy} onClick={() => lock.mutate(true)}>
          <Lock /> Lock
        </Button>
        <Button variant="outline" size="sm" disabled={busy} onClick={() => lock.mutate(false)}>
          <LockOpen /> Unlock
        </Button>
        <span className="text-xs text-muted-foreground">
          A locked server lets nobody new in. The game does not say whether it is locked.
        </span>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" disabled={busy} onClick={() => steer.mutate({ action: "restart" })}>
          <RotateCcw /> Restart mission
        </Button>
        <Button variant="outline" size="sm" disabled={busy} onClick={() => steer.mutate({ action: "reassign" })}>
          Back to role selection
        </Button>
        <Button variant="outline" size="sm" disabled={busy} onClick={() => steer.mutate({ action: "select" })}>
          Back to mission selection
        </Button>
      </div>

      {names.length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          <div className="w-64 max-w-full">
            <Select
              aria-label="Mission to load"
              value={mission}
              onChange={(e) => setMission(e.target.value)}
            >
              <option value="">Load another mission…</option>
              {names.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </Select>
          </div>
          <Button
            variant="outline"
            size="sm"
            disabled={busy || !mission}
            onClick={() => steer.mutate({ action: "change", mission })}
          >
            Load
          </Button>
        </div>
      )}
    </div>
  );
}

/** Kick and ban for one connected player. */
export function PlayerActions({
  serverId,
  player,
  onDone,
}: {
  serverId: number;
  player: AgentPlayer;
  onDone: () => void;
}) {
  const toast = useToast();
  const confirm = useConfirm();
  const queryClient = useQueryClient();

  const remove = useMutation({
    mutationFn: (how: "kick" | "ban") =>
      how === "kick" ? api.agentKick(serverId, player.uid) : api.agentBan(serverId, player.uid),
    onSuccess: (_res, how) => {
      queryClient.invalidateQueries({ queryKey: ["servers", serverId, "events"] });
      onDone();
      toast.success(how === "kick" ? `${player.name} kicked` : `${player.name} banned`);
    },
    onError: (e, how) =>
      toast.error(how === "kick" ? "The player was not kicked" : "The player was not banned", reason(e)),
  });

  const ask = async (how: "kick" | "ban") => {
    const ok = await confirm(
      how === "kick"
        ? {
            title: `Kick ${player.name}?`,
            description: "They are removed from the server and can join again.",
            confirmLabel: "Kick",
            destructive: true,
          }
        : {
            title: `Ban ${player.name}?`,
            description:
              "Their Steam ID goes on the game's ban list for this server (ban.txt in the server's folder) and they are removed. Ideal has no button to lift a ban: that is done by taking the ID out of that file and restarting the server.",
            confirmLabel: "Ban",
            destructive: true,
          },
    );
    if (ok) remove.mutate(how);
  };

  return (
    <span className="flex shrink-0 gap-1">
      <Button variant="ghost" size="sm" disabled={remove.isPending} onClick={() => ask("kick")}>
        Kick
      </Button>
      <Button
        variant="ghost"
        size="sm"
        className="text-destructive hover:text-destructive"
        disabled={remove.isPending}
        onClick={() => ask("ban")}
      >
        Ban
      </Button>
    </span>
  );
}
