import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2, Minus, Plus } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { Modset, PresetMod } from "@/lib/types";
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

/** A preset file chosen for import, and the modset to bring in line with it (none: by its name). */
export interface PresetChoice {
  file: File;
  modset?: Modset;
}

function plural(n: number, one: string, many = one + "s") {
  return `${n} ${n === 1 ? one : many}`;
}

function ModList({
  title,
  mods,
  kind,
}: {
  title: string;
  mods: PresetMod[];
  kind: "add" | "remove";
}) {
  if (mods.length === 0) return null;
  const Icon = kind === "add" ? Plus : Minus;
  return (
    <div className="flex flex-col gap-1.5">
      <p className="flex items-center gap-1.5 text-sm font-medium">
        <Icon className={kind === "add" ? "size-4 text-success" : "size-4 text-destructive"} />
        {title} ({mods.length})
      </p>
      <ul className="max-h-40 overflow-y-auto rounded-md border border-border text-sm">
        {mods.map((m) => (
          <li
            key={m.workshopId}
            className="flex items-center gap-2 border-b border-border px-3 py-1.5 last:border-b-0"
          >
            <span className="min-w-0 flex-1 truncate" title={m.name}>
              {m.name}
            </span>
            {kind === "add" && !m.known && <Badge variant="secondary">New</Badge>}
            <span className="shrink-0 font-mono text-xs text-muted-foreground">{m.workshopId}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

/**
 * Shows what importing a launcher preset would change before anything is
 * changed: a new modset, or an existing one brought in line with the preset.
 */
export function PresetImportDialog({
  choice,
  onClose,
}: {
  choice: PresetChoice | null;
  onClose: () => void;
}) {
  const toast = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [download, setDownload] = useState(true);

  useEffect(() => {
    if (choice) setDownload(true);
  }, [choice]);

  const preview = useQuery({
    // A File has no stable identity to key on; its name, size and time do.
    queryKey: [
      "preset-preview",
      choice?.modset?.id ?? 0,
      choice?.file.name,
      choice?.file.size,
      choice?.file.lastModified,
    ],
    queryFn: () => api.previewPreset(choice!.file, choice!.modset?.id),
    enabled: !!choice,
    retry: false,
    gcTime: 0,
    staleTime: Infinity,
  });
  const plan = preview.data;
  const updating = !!plan && plan.modsetId !== 0;
  const nothingToDo = updating && plan.add.length === 0 && plan.remove.length === 0;

  const apply = useMutation({
    mutationFn: () => api.importPreset(choice!.file, plan!.modsetId || undefined, download),
    onSuccess: (res) => {
      const parts = updating
        ? [`${res.add.length} added`, `${res.remove.length} removed`]
        : [plural(res.total, "mod")];
      if (res.enqueued > 0) parts.push(`${res.enqueued} queued for download`);
      toast.success(
        updating ? "Modset updated" : "Modset imported",
        `${res.modsetName}: ${parts.join(", ")}`,
      );
      queryClient.invalidateQueries({ queryKey: ["modsets"] });
      queryClient.invalidateQueries({ queryKey: ["mods"] });
      onClose();
      navigate(`/mods?modset=${res.modsetId}`);
    },
    onError: (e) =>
      toast.error("Import failed", e instanceof ApiError ? e.message : undefined),
  });

  return (
    <Dialog
      open={!!choice}
      onOpenChange={(o) => {
        if (!o && !apply.isPending) onClose();
      }}
    >
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>
            {!plan ? "Import preset" : updating ? `Update “${plan.modsetName}”` : "Import preset"}
          </DialogTitle>
          <DialogDescription>
            {preview.isLoading ? (
              <>Reading {choice?.file.name}…</>
            ) : preview.isError ? (
              <>The file could not be read as a launcher preset.</>
            ) : plan && updating ? (
              choice?.modset ? (
                <>
                  The modset will hold exactly the {plural(plan.total, "Workshop mod")} of “
                  {plan.name}”.
                </>
              ) : (
                <>
                  A modset named “{plan.modsetName}” exists already, so this updates it to the
                  preset’s {plural(plan.total, "Workshop mod")} instead of creating a second one.
                </>
              )
            ) : plan ? (
              <>
                Creates the modset “{plan.name}” with {plural(plan.total, "Workshop mod")}.
              </>
            ) : null}
          </DialogDescription>
        </DialogHeader>

        {preview.isLoading ? (
          <div className="flex items-center justify-center py-6 text-muted-foreground">
            <Loader2 className="size-5 animate-spin" />
          </div>
        ) : preview.isError ? (
          <p className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm">
            {preview.error instanceof ApiError ? preview.error.message : "Reading the file failed."}
          </p>
        ) : plan ? (
          <div className="flex flex-col gap-3">
            {updating && (
              <p className="text-sm text-muted-foreground">
                {nothingToDo
                  ? "The modset already matches the preset. Nothing to change."
                  : `${plural(plan.unchanged, "mod")} stay as they are.`}
              </p>
            )}
            <ModList
              title={updating ? "Added to the modset" : "Mods"}
              mods={plan.add}
              kind="add"
            />
            <ModList title="Removed from the modset" mods={plan.remove} kind="remove" />
            {plan.remove.length > 0 && (
              <p className="text-xs text-muted-foreground">
                Removed mods stay in the catalogue with their files, and servers that use them
                keep them. Only their place in this modset goes.
              </p>
            )}
            {plan.skippedLocal > 0 && (
              <p className="text-xs text-muted-foreground">
                {plural(plan.skippedLocal, "local mod")} in the preset{" "}
                {plan.skippedLocal === 1 ? "is" : "are"} skipped: only Workshop mods can be
                imported.
              </p>
            )}
            {plan.toDownload > 0 && (
              <label className="flex items-start gap-2 text-sm">
                <input
                  type="checkbox"
                  className="mt-1"
                  checked={download}
                  onChange={(e) => setDownload(e.target.checked)}
                />
                <span>
                  <span className="font-medium">
                    Download the {plural(plan.toDownload, "mod")} not downloaded yet
                  </span>
                  <span className="block text-xs text-muted-foreground">
                    Queued as soon as the modset is saved.
                  </span>
                </span>
              </label>
            )}
          </div>
        ) : null}

        <DialogFooter>
          <DialogClose asChild>
            <Button variant="outline" disabled={apply.isPending}>
              {preview.isError ? "Close" : "Cancel"}
            </Button>
          </DialogClose>
          {plan && (
            <Button
              disabled={apply.isPending || (nothingToDo && !(download && plan.toDownload > 0))}
              onClick={() => apply.mutate()}
            >
              {apply.isPending && <Loader2 className="size-4 animate-spin" />}
              {nothingToDo ? "Download missing mods" : updating ? "Update modset" : "Import"}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
