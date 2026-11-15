import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, GitCompareArrows, Loader2 } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { ModsetDiff, ModsetDiffEntry } from "@/lib/types";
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
import { useToast } from "@/components/ui/toast";

function plural(n: number, one: string, many = one + "s") {
  return `${n} ${n === 1 ? one : many}`;
}

function PickList({
  title,
  hint,
  entries,
  picked,
  onToggle,
}: {
  title: string;
  hint?: string;
  entries: ModsetDiffEntry[];
  picked: Set<number>;
  onToggle: (modId: number, on: boolean) => void;
}) {
  if (entries.length === 0) return null;
  return (
    <div className="flex flex-col gap-1.5">
      <p className="text-sm font-medium">
        {title} ({entries.filter((e) => picked.has(e.modId)).length} of {entries.length})
      </p>
      {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
      <ul className="max-h-40 overflow-y-auto rounded-md border border-border text-sm">
        {entries.map((e) => (
          <li key={e.modId} className="border-b border-border last:border-b-0">
            <label className="flex cursor-pointer items-center gap-3 px-3 py-1.5 hover:bg-muted/50">
              <input
                type="checkbox"
                className="size-4 shrink-0 cursor-pointer accent-primary"
                checked={picked.has(e.modId)}
                onChange={(ev) => onToggle(e.modId, ev.target.checked)}
              />
              <span className="min-w-0 flex-1 truncate" title={e.name}>
                {e.name}
              </span>
              {!e.downloaded && <Badge variant="secondary">Not downloaded</Badge>}
              <span className="shrink-0 font-mono text-xs text-muted-foreground">
                {e.workshopId}
              </span>
            </label>
          </li>
        ))}
      </ul>
    </div>
  );
}

/** What a diff asks for, in a few words. */
function describe(diff: ModsetDiff): string {
  const parts: string[] = [];
  if (diff.add.length > 0) parts.push(`${plural(diff.add.length, "mod")} to add`);
  if (diff.remove.length > 0) parts.push(`${plural(diff.remove.length, "mod")} to remove`);
  return parts.join(", ");
}

/**
 * Says whether a server still matches its modset and, when it does not, lets
 * the admin take over the difference after looking at it.
 *
 * A server copies its modset's mods when the modset is chosen and is on its
 * own from then on. A changed modset (a preset re-imported, a mod added) does
 * not reach the server until this is used.
 */
export function ModsetSync({
  serverId,
  listEdited,
}: {
  serverId: number;
  /** The mod list has unsaved edits; syncing would write under them. */
  listEdited: boolean;
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [picked, setPicked] = useState<Set<number>>(new Set());

  const diffQuery = useQuery({
    queryKey: ["serverModsetDiff", serverId],
    queryFn: () => api.getServerModsetDiff(serverId),
  });
  const diff = diffQuery.data;

  // Each time the dialog opens: what follows the modset is ticked, what was
  // added by hand is left for the admin to decide.
  useEffect(() => {
    if (open && diff) {
      setPicked(new Set([...diff.add, ...diff.remove].map((e) => e.modId)));
    }
    // Only on opening: a refetch while the dialog is open must not undo ticks.
  }, [open]);

  const toggle = (modId: number, on: boolean) =>
    setPicked((prev) => {
      const next = new Set(prev);
      if (on) next.add(modId);
      else next.delete(modId);
      return next;
    });

  const sync = useMutation({
    mutationFn: () => {
      const add = diff!.add.filter((e) => picked.has(e.modId)).map((e) => e.modId);
      const remove = [...diff!.remove, ...diff!.extra]
        .filter((e) => picked.has(e.modId))
        .map((e) => e.modId);
      return api.syncServerModset(serverId, add, remove);
    },
    onSuccess: (res) => {
      toast.success(
        "Mod list updated from the modset",
        `${res.added} added, ${res.removed} removed. The server folder has been provisioned.`,
      );
      queryClient.setQueryData(["serverModsetDiff", serverId], res.diff);
      queryClient.invalidateQueries({ queryKey: ["serverMods", serverId] });
      queryClient.invalidateQueries({ queryKey: ["serverKeys", serverId] });
      queryClient.invalidateQueries({ queryKey: ["serverModSignatures", serverId] });
      queryClient.invalidateQueries({ queryKey: ["launch", serverId] });
      setOpen(false);
    },
    onError: (e) => {
      toast.error("The mod list was not changed", e instanceof ApiError ? e.message : undefined);
      // The difference may be another one by now.
      void diffQuery.refetch();
    },
  });

  if (!diff || diff.modsetId === 0) return null;

  const changed = diff.add.length + diff.remove.length > 0;
  const missing = diff.add.filter((e) => picked.has(e.modId) && !e.downloaded).length;

  return (
    <>
      <div
        className={
          changed
            ? "flex flex-wrap items-center gap-3 rounded-md border border-warning/30 bg-warning/10 px-4 py-3 text-sm"
            : "flex flex-wrap items-center gap-3 rounded-md border border-border px-4 py-3 text-sm text-muted-foreground"
        }
      >
        {changed ? (
          <GitCompareArrows className="size-4 shrink-0 text-warning" />
        ) : (
          <CheckCircle2 className="size-4 shrink-0 text-success" />
        )}
        <span className="min-w-0 flex-1">
          {changed ? (
            <>
              <span className="font-medium text-foreground">
                The modset “{diff.modsetName}” differs from this server:
              </span>{" "}
              {describe(diff)}.
            </>
          ) : (
            <>This server has every mod of the modset “{diff.modsetName}”.</>
          )}
          {diff.extra.length > 0 && (
            <> {plural(diff.extra.length, "mod")} here {diff.extra.length === 1 ? "was" : "were"} added by hand.</>
          )}
        </span>
        {(changed || diff.extra.length > 0) && (
          <Button
            size="sm"
            variant={changed ? "default" : "outline"}
            disabled={listEdited}
            title={listEdited ? "Save or discard your edits to the list first" : undefined}
            onClick={() => setOpen(true)}
          >
            {changed ? "Sync from modset" : "Review"}
          </Button>
        )}
        {listEdited && changed && (
          <span className="w-full text-xs text-muted-foreground">
            Save or discard your edits to the list before syncing.
          </span>
        )}
      </div>

      <Dialog open={open} onOpenChange={(o) => !sync.isPending && setOpen(o)}>
        <DialogContent className="sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>Sync from “{diff.modsetName}”</DialogTitle>
            <DialogDescription>
              Untick what this server should not take over. Mods that stay keep their place in
              the load order, how they are loaded and whether they are switched on; new mods go
              to the end of the list.
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-3">
            <PickList
              title="Add to this server"
              entries={diff.add}
              picked={picked}
              onToggle={toggle}
            />
            <PickList
              title="Remove from this server"
              hint="They came from the modset and have left it since."
              entries={diff.remove}
              picked={picked}
              onToggle={toggle}
            />
            <PickList
              title="Added by hand"
              hint="Not in the modset. They stay unless you tick them for removal."
              entries={diff.extra}
              picked={picked}
              onToggle={toggle}
            />
            {missing > 0 && (
              <p className="text-xs text-muted-foreground">
                {plural(missing, "mod")} to add {missing === 1 ? "is" : "are"} not downloaded yet.
                Download {missing === 1 ? "it" : "them"} on the Mods page before the next start.
              </p>
            )}
            <p className="text-xs text-muted-foreground">
              The change is saved at once and the server folder is provisioned. A running server
              loads the new list at its next start.
            </p>
          </div>
          <DialogFooter>
            <DialogClose asChild>
              <Button variant="outline" disabled={sync.isPending}>
                Cancel
              </Button>
            </DialogClose>
            <Button disabled={sync.isPending || picked.size === 0} onClick={() => sync.mutate()}>
              {sync.isPending && <Loader2 className="size-4 animate-spin" />}
              Apply to this server
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
