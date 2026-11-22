import { useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleAlert, CircleCheck, FileUp, Loader2 } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { formatSize } from "@/lib/utils";
import type { FasterImportResult, FasterProfile } from "@/lib/types";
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
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";

function plural(n: number, one: string, many = one + "s") {
  return `${n} ${n === 1 ? one : many}`;
}

/** One line on what a profile is: where it listens and what it loads. */
function profileSummary(p: FasterProfile): string {
  const parts = [`port ${p.port}`];
  const mods = [plural(p.mods.client, "mod")];
  if (p.mods.server > 0) mods.push(`${p.mods.server} server-only`);
  if (p.mods.optional > 0) mods.push(`${p.mods.optional} key-only`);
  parts.push(mods.join(", "));
  if (p.headless > 0) parts.push(plural(p.headless, "headless client"));
  if (p.cdlcs.length > 0) parts.push(`DLC ${p.cdlcs.join(", ")}`);
  return parts.join(" · ");
}

function Notes({ notes }: { notes: string[] }) {
  if (notes.length === 0) return null;
  return (
    <ul className="mt-1 flex flex-col gap-0.5 text-xs text-muted-foreground">
      {notes.map((n) => (
        <li key={n}>{n}</li>
      ))}
    </ul>
  );
}

function ImportResult({ result, onNavigate }: { result: FasterImportResult; onNavigate: () => void }) {
  const next: string[] = [];
  if (result.created > 0) {
    next.push(
      "Sign in to Steam under Settings if you have not yet: FASTER's saved password can only be read on the PC it was saved on.",
      "Upload the mission files on each server's Missions tab. They are not part of FASTER's settings file.",
      "Check that the servers' branch is installed on the Branches page before the first start.",
    );
    if (result.servers.some((s) => s.notes.some((n) => n.includes("local mod")))) {
      next.push(
        "Add the local mods that were left out on each server's Mods tab, once their folders are on this machine.",
      );
    }
  }
  return (
    <div className="flex flex-col gap-3">
      <ul className="max-h-[45vh] overflow-y-auto rounded-md border border-border text-sm">
        {result.servers.map((s) => (
          <li key={s.profileId} className="border-b border-border px-3 py-2 last:border-b-0">
            <div className="flex items-center gap-2">
              {s.serverId ? (
                <CircleCheck className="size-4 shrink-0 text-success" />
              ) : (
                <CircleAlert className="size-4 shrink-0 text-destructive" />
              )}
              {s.serverId ? (
                <Link
                  to={`/servers/${s.serverId}`}
                  onClick={onNavigate}
                  className="min-w-0 truncate font-medium underline-offset-4 hover:underline"
                >
                  {s.name}
                </Link>
              ) : (
                <span className="min-w-0 truncate font-medium">{s.name}</span>
              )}
              {s.serverId ? (
                <span className="shrink-0 text-xs text-muted-foreground">
                  {plural(s.mods, "mod")}
                  {s.modsetName ? ` · modset “${s.modsetName}”` : ""}
                </span>
              ) : (
                <Badge variant="destructive">Not imported</Badge>
              )}
            </div>
            {s.error && <p className="mt-1 text-xs text-destructive">{s.error}</p>}
            <Notes notes={s.notes} />
          </li>
        ))}
      </ul>
      {result.apiKeySet && (
        <p className="text-xs text-muted-foreground">
          FASTER’s Steam Web API key was saved in Ideal’s settings.
        </p>
      )}
      {next.length > 0 && (
        <div className="text-sm">
          <p className="font-medium">What is left to do</p>
          <ul className="mt-1 list-disc pl-5 text-xs text-muted-foreground">
            {next.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}

/**
 * Imports the server profiles of a FASTER settings file: choose the file, see
 * what it holds and what would be created, then create it.
 */
export function FasterImportDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const fileInput = useRef<HTMLInputElement>(null);
  const [file, setFile] = useState<File | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [branchId, setBranchId] = useState(0);
  const [download, setDownload] = useState(true);
  const [result, setResult] = useState<FasterImportResult | null>(null);

  useEffect(() => {
    if (open) {
      setFile(null);
      setResult(null);
      setDownload(true);
    }
  }, [open]);

  const preview = useQuery({
    // A File has no stable identity to key on; its name, size and time do.
    queryKey: ["faster-preview", file?.name, file?.size, file?.lastModified],
    queryFn: () => api.previewFasterImport(file!),
    enabled: open && !!file,
    retry: false,
    gcTime: 0,
    staleTime: Infinity,
  });
  const plan = preview.data;

  // Profiles Ideal has a server for already start unticked: importing the
  // same file twice must not double every server by accident.
  useEffect(() => {
    if (!plan) return;
    setSelected(new Set(plan.profiles.filter((p) => !p.exists).map((p) => p.id)));
    setBranchId(plan.defaultBranchId);
  }, [plan]);

  const chosen = useMemo(
    () => (plan ? plan.profiles.filter((p) => selected.has(p.id)) : []),
    [plan, selected],
  );
  // Profiles share mods, so each missing mod is counted once.
  const missing = useMemo(() => {
    const sizes = new Map<string, number>();
    for (const p of chosen) for (const m of p.toDownload) sizes.set(m.workshopId, m.sizeBytes);
    let bytes = 0;
    for (const size of sizes.values()) bytes += size;
    return { count: sizes.size, bytes };
  }, [chosen]);
  const branch = plan?.branches.find((b) => b.id === branchId);

  const apply = useMutation({
    mutationFn: () =>
      api.importFaster(file!, {
        profiles: chosen.map((p) => p.id),
        branchId,
        download: download && missing.count > 0,
      }),
    onSuccess: (res) => {
      setResult(res);
      const parts = [plural(res.created, "server") + " created"];
      if (res.failed > 0) parts.push(`${res.failed} not imported`);
      if (res.enqueued > 0) parts.push(`${plural(res.enqueued, "mod")} queued for download`);
      if (res.created > 0) toast.success("FASTER import done", parts.join(", "));
      else toast.error("Nothing was imported", "See the list for what went wrong.");
      for (const key of ["servers", "modsets", "mods", "settings", "queue"]) {
        queryClient.invalidateQueries({ queryKey: [key] });
      }
    },
    onError: (e) => toast.error("Import failed", e instanceof ApiError ? e.message : undefined),
  });

  const toggle = (id: string, on: boolean) =>
    setSelected((prev) => {
      const next = new Set(prev);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  const allTicked = !!plan && selected.size === plan.profiles.length;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o && !apply.isPending) onClose();
      }}
    >
      {/* One column that may shrink: a long host name or parameter line must not widen the dialog. */}
      <DialogContent className="grid-cols-[minmax(0,1fr)] sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>Import from FASTER</DialogTitle>
          <DialogDescription>
            {result ? (
              <>
                {plural(result.created, "server")} created
                {result.failed > 0 ? `, ${result.failed} not imported` : ""}. They are stopped; open
                one to look it over.
              </>
            ) : !file ? (
              <>
                Recreates the server profiles of FASTER as Ideal servers, each with its server.cfg,
                basic.cfg, difficulty settings, launch parameters and mods.
              </>
            ) : preview.isLoading ? (
              <>Reading {file.name}…</>
            ) : preview.isError ? (
              <>The file could not be read as FASTER’s settings.</>
            ) : plan ? (
              <>
                {file.name} holds {plural(plan.profiles.length, "server profile")}. Each ticked one
                becomes a stopped server with a modset of its name. Nothing that exists is changed.
              </>
            ) : null}
          </DialogDescription>
        </DialogHeader>

        <input
          ref={fileInput}
          type="file"
          accept=".config,.xml,text/xml,application/xml"
          className="hidden"
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f) setFile(f);
            e.target.value = "";
          }}
        />

        {result ? (
          <ImportResult result={result} onNavigate={onClose} />
        ) : !file ? (
          <div className="flex flex-col gap-3 text-sm">
            <p>
              FASTER keeps everything in one file named <span className="font-mono">user.config</span>.
              On the PC FASTER runs on it is here, in the folder of the FASTER version you use:
            </p>
            <p className="break-all rounded-md border border-border bg-muted/40 px-3 py-2 font-mono text-xs">
              %LocalAppData%\FoxliCorp\FASTER_StrongName_…\&lt;version&gt;\user.config
            </p>
            <p className="text-xs text-muted-foreground">
              Paste <span className="font-mono">%LocalAppData%\FoxliCorp</span> into the address bar
              of the file window to get there. The file is only read; you see what will be created
              before anything is.
            </p>
            <div>
              <Button onClick={() => fileInput.current?.click()}>
                <FileUp className="size-4" />
                Choose user.config
              </Button>
            </div>
          </div>
        ) : preview.isLoading ? (
          <div className="flex items-center justify-center py-6 text-muted-foreground">
            <Loader2 className="size-5 animate-spin" />
          </div>
        ) : preview.isError ? (
          <p className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm">
            {preview.error instanceof ApiError ? preview.error.message : "Reading the file failed."}
          </p>
        ) : plan ? (
          <div className="flex flex-col gap-3">
            <div className="flex items-center justify-between text-sm">
              <p className="font-medium">
                Profiles ({selected.size} of {plan.profiles.length})
              </p>
              <button
                type="button"
                className="text-xs text-muted-foreground underline-offset-4 hover:underline"
                onClick={() =>
                  setSelected(new Set(allTicked ? [] : plan.profiles.map((p) => p.id)))
                }
              >
                {allTicked ? "Untick all" : "Tick all"}
              </button>
            </div>
            <ul className="max-h-[38vh] overflow-y-auto rounded-md border border-border text-sm">
              {plan.profiles.map((p) => (
                <li key={p.id} className="border-b border-border last:border-b-0">
                  <label className="flex cursor-pointer items-start gap-3 px-3 py-2">
                    <input
                      type="checkbox"
                      className="mt-1"
                      checked={selected.has(p.id)}
                      onChange={(e) => toggle(p.id, e.target.checked)}
                    />
                    <span className="min-w-0 flex-1">
                      <span className="flex items-center gap-2">
                        <span className="min-w-0 truncate font-medium" title={p.name}>
                          {p.name}
                        </span>
                        {p.exists && <Badge variant="warning">Already in Ideal</Badge>}
                      </span>
                      <span className="block truncate text-xs text-muted-foreground" title={p.hostname}>
                        {p.hostname ? `${p.hostname} · ` : ""}
                        {profileSummary(p)}
                      </span>
                      {p.launchParams && (
                        <span className="block truncate font-mono text-xs text-muted-foreground" title={p.launchParams}>
                          {p.launchParams}
                        </span>
                      )}
                      {p.missions.length > 0 && (
                        <span className="block text-xs text-muted-foreground">
                          Missions to upload afterwards: {p.missions.join(", ")}
                        </span>
                      )}
                      <Notes notes={p.notes} />
                    </span>
                  </label>
                </li>
              ))}
            </ul>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="faster-branch">Game branch for these servers</Label>
              <Select
                id="faster-branch"
                value={String(branchId)}
                onChange={(e) => setBranchId(Number(e.target.value))}
              >
                {plan.branches.map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.name}
                    {b.installed ? "" : " (not installed)"}
                  </option>
                ))}
              </Select>
              {branch && !branch.installed && (
                <p className="text-xs text-muted-foreground">
                  This branch is not installed yet. The servers are created all the same; install
                  it on the Branches page before you start one.
                </p>
              )}
            </div>

            {missing.count > 0 && (
              <label className="flex items-start gap-2 text-sm">
                <input
                  type="checkbox"
                  className="mt-1"
                  checked={download}
                  onChange={(e) => setDownload(e.target.checked)}
                />
                <span>
                  <span className="font-medium">
                    Download the {plural(missing.count, "mod")} not downloaded yet
                    {missing.bytes > 0 ? ` (about ${formatSize(missing.bytes)})` : ""}
                  </span>
                  <span className="block text-xs text-muted-foreground">
                    Queued as soon as the servers are created. Needs a Steam sign-in under Settings.
                  </span>
                </span>
              </label>
            )}

            <p className="text-xs text-muted-foreground">
              Not imported: the Steam sign-in (FASTER’s saved password can only be read on the PC it
              was saved on) and mission files (they are not in this file).
              {plan.apiKey === "set"
                ? " FASTER’s Steam Web API key is saved in Ideal’s settings, which have none."
                : ""}
            </p>
          </div>
        ) : null}

        <DialogFooter>
          {result ? (
            <DialogClose asChild>
              <Button>Done</Button>
            </DialogClose>
          ) : (
            <>
              <DialogClose asChild>
                <Button variant="outline" disabled={apply.isPending}>
                  {preview.isError ? "Close" : "Cancel"}
                </Button>
              </DialogClose>
              {file && preview.isError && (
                <Button onClick={() => fileInput.current?.click()}>Choose another file</Button>
              )}
              {plan && (
                <Button
                  disabled={apply.isPending || chosen.length === 0 || !branch}
                  onClick={() => apply.mutate()}
                >
                  {apply.isPending && <Loader2 className="size-4 animate-spin" />}
                  Import {plural(chosen.length, "server")}
                </Button>
              )}
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
