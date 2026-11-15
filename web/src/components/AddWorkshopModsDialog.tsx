import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, CheckCircle2, Loader2, Plus } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { BulkAddResponse, BulkAddStatus } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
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

/** Most Workshop items one request may name; the server enforces it too. */
const MAX_MODS = 500;

/** The ids in a pasted text, the way the server will read them. */
function countIds(text: string): number {
  const ids = new Set<string>();
  for (const raw of text.split(/[\s,;|]+/)) {
    const token = raw.replace(/^["'<>()[\]{}]+|["'<>()[\]{}]+$/g, "");
    if (!token) continue;
    const candidate = /[?&]id=(\d+)/.exec(token)?.[1] ?? token;
    if (!/^\d{1,20}$/.test(candidate)) continue;
    const id = candidate.replace(/^0+/, "");
    if (id) ids.add(id);
  }
  return ids.size;
}

const PROBLEM_LABEL: Partial<Record<BulkAddStatus, string>> = {
  not_found: "not found on the Workshop (wrong number, or hidden)",
  wrong_game: "is a Workshop item of another game",
};

function plural(n: number, one: string, many = one + "s") {
  return `${n} ${n === 1 ? one : many}`;
}

/** One line saying what an "add mods" request did. */
function summary(res: BulkAddResponse): string {
  const parts: string[] = [];
  if (res.added > 0) parts.push(`${plural(res.added, "mod")} added`);
  if (res.existing > 0) {
    parts.push(`${res.existing} already in the catalogue`);
  }
  if (res.linked > 0) parts.push(`${res.linked} put into the modset`);
  if (res.enqueued > 0) parts.push(`${res.enqueued} queued for download`);
  return parts.join(", ") || "Nothing was added";
}

/**
 * Adds Workshop mods from pasted text: ids or links, one or many. The server
 * looks all of them up on Steam together and says per mod what happened.
 */
export function AddWorkshopModsDialog({ modset }: { modset?: number }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const [targetModset, setTargetModset] = useState<string>(modset ? String(modset) : "");
  const [download, setDownload] = useState(true);
  const [result, setResult] = useState<BulkAddResponse | null>(null);
  const { data: modsets } = useQuery({ queryKey: ["modsets"], queryFn: () => api.getModsets() });

  const found = useMemo(() => countIds(text), [text]);

  const openDialog = () => {
    setText("");
    setResult(null);
    setTargetModset(modset ? String(modset) : "");
    setOpen(true);
  };

  const add = useMutation({
    mutationFn: () =>
      api.bulkAddMods(text, targetModset ? Number(targetModset) : null, download),
    onSuccess: (res) => {
      queryClient.invalidateQueries({ queryKey: ["mods"] });
      if (res.failed === 0 && res.rejectedCount === 0) {
        toast.success(res.added > 0 ? "Mods added" : "Nothing new to add", summary(res));
        setOpen(false);
      } else {
        // Something was left out: keep the dialog open and say what.
        setResult(res);
      }
    },
    onError: (e) =>
      toast.error("Could not add the mods", e instanceof ApiError ? e.message : undefined),
  });

  const problems = result?.results.filter((r) => PROBLEM_LABEL[r.status]) ?? [];

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <Button variant="outline" onClick={openDialog}>
        <Plus className="size-4" /> Add mods
      </Button>
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Add mods from the Workshop</DialogTitle>
          <DialogDescription>
            Paste Workshop IDs or links, one or many, in any mix. Names are fetched from Steam.
          </DialogDescription>
        </DialogHeader>

        {result ? (
          <div className="flex flex-col gap-3">
            <p className="flex items-start gap-2 text-sm">
              <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-success" />
              <span>{summary(result)}.</span>
            </p>
            {problems.length > 0 && (
              <div className="flex flex-col gap-1.5">
                <p className="flex items-center gap-2 text-sm font-medium">
                  <AlertTriangle className="size-4 text-warning" />
                  {plural(problems.length, "item")} could not be added
                </p>
                <ul className="max-h-40 overflow-y-auto rounded-md border border-border text-sm">
                  {problems.map((p) => (
                    <li key={p.workshopId} className="border-b border-border px-3 py-1.5 last:border-b-0">
                      <span className="font-mono">{p.workshopId}</span>
                      {p.name ? <> ({p.name})</> : null}{" "}
                      <span className="text-muted-foreground">{PROBLEM_LABEL[p.status]}</span>
                    </li>
                  ))}
                </ul>
              </div>
            )}
            {result.rejectedCount > 0 && (
              <div className="flex flex-col gap-1.5">
                <p className="flex items-center gap-2 text-sm font-medium">
                  <AlertTriangle className="size-4 text-warning" />
                  {plural(result.rejectedCount, "entry", "entries")} in the text{" "}
                  {result.rejectedCount === 1 ? "is" : "are"} neither an ID nor a Workshop link
                </p>
                <p className="break-all rounded-md border border-border px-3 py-1.5 font-mono text-xs text-muted-foreground">
                  {result.rejected.join("  ")}
                  {result.rejectedCount > result.rejected.length ? "  …" : ""}
                </p>
              </div>
            )}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setResult(null)}>
                Back to the text
              </Button>
              <DialogClose asChild>
                <Button type="button">Done</Button>
              </DialogClose>
            </DialogFooter>
          </div>
        ) : (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (found > 0 && found <= MAX_MODS) add.mutate();
            }}
            className="flex flex-col gap-4"
          >
            <div className="flex flex-col gap-2">
              <Label htmlFor="bulk-mods-text">Workshop IDs or links</Label>
              <textarea
                id="bulk-mods-text"
                value={text}
                onChange={(e) => setText(e.target.value)}
                rows={6}
                autoFocus
                spellCheck={false}
                placeholder={
                  "450814997\nhttps://steamcommunity.com/sharedfiles/filedetails/?id=463939057"
                }
                className="w-full rounded-md border border-input bg-background px-3 py-2 font-mono text-sm placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              />
              <p
                className={
                  found > MAX_MODS ? "text-xs text-destructive" : "text-xs text-muted-foreground"
                }
                aria-live="polite"
              >
                {found > MAX_MODS
                  ? `${found} mods found. The limit is ${MAX_MODS} at once.`
                  : found > 0
                    ? `${plural(found, "mod")} found in the text.`
                    : "Separate them with new lines, blanks or commas."}
              </p>
            </div>
            <div className="flex flex-col gap-2">
              <Label htmlFor="bulk-mods-modset">Add to modset (optional)</Label>
              <Select
                id="bulk-mods-modset"
                value={targetModset}
                onChange={(e) => setTargetModset(e.target.value)}
              >
                <option value="">None (catalogue only)</option>
                {modsets?.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name}
                  </option>
                ))}
              </Select>
            </div>
            <label className="flex items-start gap-2 text-sm">
              <input
                type="checkbox"
                className="mt-1"
                checked={download}
                onChange={(e) => setDownload(e.target.checked)}
              />
              <span>
                <span className="font-medium">Download right away</span>
                <span className="block text-xs text-muted-foreground">
                  Queues every one of them that is not downloaded yet.
                </span>
              </span>
            </label>
            <DialogFooter>
              <DialogClose asChild>
                <Button type="button" variant="outline">
                  Cancel
                </Button>
              </DialogClose>
              <Button type="submit" disabled={add.isPending || found === 0 || found > MAX_MODS}>
                {add.isPending && <Loader2 className="size-4 animate-spin" />}
                {found > 1 ? `Add ${found} mods` : "Add mod"}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
