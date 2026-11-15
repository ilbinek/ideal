import { useEffect, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Clock, Loader2, RotateCcw, Users, X } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { DriftItem, ServerStatusSnapshot } from "@/lib/types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";

function plural(n: number, one: string, many = one + "s") {
  return `${n} ${n === 1 ? one : many}`;
}

/** What changed since the server started, in a few words. */
export function driftSummary(drift: DriftItem[] | undefined): string {
  const count = (kind: DriftItem["kind"]) => (drift ?? []).filter((d) => d.kind === kind).length;
  const parts: string[] = [];
  if (count("branch_updated") > 0) parts.push("the game files were updated");
  if (count("branch_changed") > 0) parts.push("it was moved to another branch");
  if (count("mod_updated") > 0) parts.push(`${plural(count("mod_updated"), "mod")} updated`);
  if (count("mod_added") > 0) parts.push(`${plural(count("mod_added"), "mod")} added`);
  if (count("mod_removed") > 0) parts.push(`${plural(count("mod_removed"), "mod")} removed`);
  return parts.join(", ");
}

const DRIFT_LABEL: Record<DriftItem["kind"], string> = {
  branch_updated: "Game updated",
  branch_changed: "Branch changed",
  mod_updated: "Updated",
  mod_added: "Added",
  mod_removed: "Removed",
};

/** Every change by name, for a tooltip. */
function driftTitle(drift: DriftItem[] | undefined): string {
  return (drift ?? []).map((d) => `${DRIFT_LABEL[d.kind]}: ${d.name}`).join("\n");
}

/** A small marker for lists: this running server no longer runs what a start would load. */
export function RestartNeededBadge({ live }: { live?: ServerStatusSnapshot }) {
  if (!live?.restartNeeded) return null;
  return (
    <Badge variant="warning" title={driftTitle(live.drift)}>
      restart needed
    </Badge>
  );
}

function clock(unixSeconds: number): string {
  return new Date(unixSeconds * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

/** Minutes until a moment, rounded up, re-counted every few seconds. */
function useMinutesUntil(unixSeconds: number | undefined): number {
  // The clock is read on every render; the timer only makes sure there is one
  // often enough. Keeping the time in state would show a count that is as old
  // as the last tick when the moment itself changes.
  const [, tick] = useState(0);
  useEffect(() => {
    if (!unixSeconds) return;
    const timer = setInterval(() => tick((n) => n + 1), 5000);
    return () => clearInterval(timer);
  }, [unixSeconds]);
  if (!unixSeconds) return 0;
  return Math.max(0, Math.ceil((unixSeconds * 1000 - Date.now()) / 60_000));
}

const LEADS = [5, 10, 15, 30, 60];

/**
 * Ways to restart other than right now: in some minutes with the players
 * warned on the way, or as soon as the server is empty.
 */
export function RestartLaterDialog({
  serverId,
  live,
  open,
  onOpenChange,
}: {
  serverId: number;
  live?: ServerStatusSnapshot;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const toast = useToast();
  const [minutes, setMinutes] = useState(10);
  const playersKnown = live?.players !== undefined;
  const onError = (e: unknown) =>
    toast.error("The restart was not planned", e instanceof ApiError ? e.message : undefined);

  const timed = useMutation({
    mutationFn: () => api.requestRestart(serverId, minutes),
    onSuccess: () => {
      toast.success(`Restart in ${minutes} minutes`, "The players are told now and again shortly before.");
      onOpenChange(false);
    },
    onError,
  });
  const whenEmpty = useMutation({
    mutationFn: () => api.requestRestartWhenEmpty(serverId),
    onSuccess: () => {
      toast.success("Restart when empty", "It restarts once nobody has been on it for a minute.");
      onOpenChange(false);
    },
    onError,
  });
  const busy = timed.isPending || whenEmpty.isPending;

  return (
    <Dialog open={open} onOpenChange={(o) => !busy && onOpenChange(o)}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Restart later</DialogTitle>
          <DialogDescription>
            {live?.restartNeeded
              ? `Since this server started, ${driftSummary(live.drift)}. It picks that up at its next start.`
              : "Restart this server without throwing the players out unannounced."}
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-4 text-sm">
          <div className="flex flex-col gap-2 rounded-md border border-border p-3">
            <p className="flex items-center gap-2 font-medium">
              <Clock className="size-4" /> In a while, with a warning
            </p>
            <p className="text-xs text-muted-foreground">
              The players are told in chat at once and again at the warning times set on the
              Automation tab. Telling them needs RCON; without it the server restarts unannounced.
            </p>
            <div className="flex items-center gap-2">
              <div className="w-40">
                <Select
                  value={String(minutes)}
                  onChange={(e) => setMinutes(Number(e.target.value))}
                  aria-label="Minutes until the restart"
                >
                  {LEADS.map((m) => (
                    <option key={m} value={m}>
                      in {m} minutes
                    </option>
                  ))}
                </Select>
              </div>
              <Button disabled={busy} onClick={() => timed.mutate()}>
                {timed.isPending && <Loader2 className="size-4 animate-spin" />}
                Plan restart
              </Button>
            </div>
          </div>

          <div className="flex flex-col gap-2 rounded-md border border-border p-3">
            <p className="flex items-center gap-2 font-medium">
              <Users className="size-4" /> When the server is empty
            </p>
            <p className="text-xs text-muted-foreground">
              {playersKnown
                ? `Restarts once nobody has been connected for a minute. Players now: ${live?.players}.`
                : "Ideal cannot tell how many players this server has, so it cannot wait for it to be empty. That needs the server add-on, which is not connected to this server."}
            </p>
            <div>
              <Button
                variant="outline"
                disabled={busy || !playersKnown}
                onClick={() => whenEmpty.mutate()}
              >
                {whenEmpty.isPending && <Loader2 className="size-4 animate-spin" />}
                Restart when empty
              </Button>
            </div>
          </div>
        </div>

        <DialogFooter>
          <DialogClose asChild>
            <Button variant="outline" disabled={busy}>
              Close
            </Button>
          </DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * The strip on a server's page that says a restart is needed or on its way,
 * with what can be done about it.
 */
export function RestartBanner({
  serverId,
  live,
  onRestartNow,
  restartBusy,
  onRestartLater,
}: {
  serverId: number;
  live?: ServerStatusSnapshot;
  onRestartNow: () => void;
  restartBusy: boolean;
  onRestartLater: () => void;
}) {
  const toast = useToast();
  const minutesLeft = useMinutesUntil(live?.adhocRestartAt);
  const cancel = useMutation({
    mutationFn: () => api.cancelRequestedRestart(serverId),
    onSuccess: () => toast.success("Restart called off"),
    onError: (e) =>
      toast.error("Could not call the restart off", e instanceof ApiError ? e.message : undefined),
  });

  if (!live || live.status !== "running") return null;
  const pending = !!live.adhocRestartAt || !!live.restartWhenEmpty;
  if (!pending && !live.restartNeeded) return null;

  return (
    <div className="flex flex-wrap items-center gap-3 rounded-md border border-warning/30 bg-warning/10 px-4 py-3 text-sm">
      {pending ? (
        <Clock className="size-4 shrink-0 text-warning" />
      ) : (
        <RotateCcw className="size-4 shrink-0 text-warning" />
      )}
      <div className="min-w-0 flex-1">
        {live.adhocRestartAt ? (
          <p className="font-medium">
            Restarting at {clock(live.adhocRestartAt)}, in {plural(minutesLeft, "minute")}.
            Players are warned in chat on the way, where RCON is set up.
          </p>
        ) : live.restartWhenEmpty ? (
          <p className="font-medium">
            Restarting as soon as the server has been empty for a minute.
            {live.players !== undefined ? ` Players now: ${live.players}.` : " The player count is not known right now."}
          </p>
        ) : (
          <p className="font-medium">This server needs a restart.</p>
        )}
        {live.restartNeeded && (
          <p className="text-muted-foreground" title={driftTitle(live.drift)}>
            Since it started, {driftSummary(live.drift)}. It keeps running what it started with
            until then.
          </p>
        )}
      </div>
      {pending ? (
        <Button size="sm" variant="outline" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
          <X className="size-3.5" /> Call off
        </Button>
      ) : (
        <>
          <Button size="sm" disabled={restartBusy} onClick={onRestartNow}>
            <RotateCcw className="size-3.5" /> Restart now
          </Button>
          <Button size="sm" variant="outline" onClick={onRestartLater}>
            <Clock className="size-3.5" /> Restart later
          </Button>
        </>
      )}
    </div>
  );
}
