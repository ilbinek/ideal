import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ChevronDown,
  ChevronUp,
  GripVertical,
  KeyRound,
  Loader2,
  MonitorSmartphone,
  Plus,
  RefreshCw,
  Search,
  Server,
  Trash2,
} from "lucide-react";
import { api } from "@/lib/api";
import { cn } from "@/lib/utils";
import { useUnsavedChanges } from "@/hooks/useUnsavedChanges";
import { ModsetSync } from "./ModsetSync";
import { QueryError } from "@/components/QueryError";
import { SignatureBadge } from "@/components/SignatureBadge";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { useConfirm } from "@/components/ui/confirm";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import type { Mod, ServerMod } from "@/lib/types";

type ModLoadMode = "client" | "server" | "optional";

function modLoadMode(m: ServerMod): ModLoadMode {
  if (m.optional) return "optional";
  return m.isServerMod ? "server" : "client";
}

function withLoadMode(m: ServerMod, mode: ModLoadMode): ServerMod {
  return { ...m, isServerMod: mode === "server", optional: mode === "optional" };
}

const LOAD_MODE_BADGES: Record<
  ModLoadMode,
  {
    label: string;
    title: string;
    variant: "outline" | "info" | "secondary";
    Icon: typeof Server;
  }
> = {
  client: {
    label: "client + server",
    title: "Loaded with -mod: required on the server and on every client.",
    variant: "outline",
    Icon: MonitorSmartphone,
  },
  server: {
    label: "server only",
    title: "Loaded with -serverMod: runs on the server only; clients do not need it.",
    variant: "info",
    Icon: Server,
  },
  optional: {
    label: "key only",
    title:
      "Not loaded. Only its .bikey is added to the server, so clients may run it optionally.",
    variant: "secondary",
    Icon: KeyRound,
  },
};

function LoadModeBadge({ mode, warn }: { mode: ModLoadMode; warn?: boolean }) {
  const { label, title, variant, Icon } = LOAD_MODE_BADGES[mode];
  return (
    <Badge variant={warn ? "warning" : variant} title={title} className="shrink-0">
      <Icon className="size-3" />
      {label}
    </Badge>
  );
}

function LoadModeOptions() {
  return (
    <>
      <option value="client">Client &amp; server (-mod)</option>
      <option value="server">Server only (-serverMod)</option>
      <option value="optional">Optional (key only)</option>
    </>
  );
}

/** A mod in the list being edited. The key stays with the row while it is moved. */
interface Row {
  key: string;
  mod: ServerMod;
}

let nextRowKey = 1;
const toRows = (mods: ServerMod[]): Row[] => mods.map((mod) => ({ key: `m${nextRowKey++}`, mod }));

/** What of a list is saved, in order: two lists that agree on this are the same list. */
function fingerprint(mods: ServerMod[]): string {
  return JSON.stringify(
    mods.map((m) => [
      m.modId ?? null,
      m.customPath ?? "",
      m.label,
      m.isServerMod,
      !!m.optional,
      m.enabled !== false,
    ]),
  );
}

function moveRow(rows: Row[], from: number, to: number): Row[] {
  if (from === to || from < 0 || to < 0 || from >= rows.length || to >= rows.length) return rows;
  const next = [...rows];
  const [row] = next.splice(from, 1);
  next.splice(to, 0, row);
  return next;
}

/** Pick several mods from the catalog at once, with a search. */
function AddModsDialog({
  open,
  onOpenChange,
  catalog,
  loading,
  onServer,
  onAdd,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  catalog: Mod[];
  loading: boolean;
  /** Mods already in the server's list; they are not offered again. */
  onServer: Set<number>;
  onAdd: (mods: Mod[], mode: ModLoadMode) => void;
}) {
  const [search, setSearch] = useState("");
  const [picked, setPicked] = useState<Set<number>>(new Set());
  const [mode, setMode] = useState<ModLoadMode>("client");

  useEffect(() => {
    if (open) {
      setSearch("");
      setPicked(new Set());
      setMode("client");
    }
  }, [open]);

  const available = useMemo(
    () =>
      catalog
        .filter((m) => !onServer.has(m.id))
        .sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: "base" })),
    [catalog, onServer],
  );
  const shown = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return available;
    return available.filter(
      (m) => m.name.toLowerCase().includes(q) || m.workshopId.toLowerCase().includes(q),
    );
  }, [available, search]);

  const allShownPicked = shown.length > 0 && shown.every((m) => picked.has(m.id));
  const toggle = (id: number) =>
    setPicked((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  const toggleShown = () =>
    setPicked((prev) => {
      const next = new Set(prev);
      for (const m of shown) {
        if (allShownPicked) next.delete(m.id);
        else next.add(m.id);
      }
      return next;
    });

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>Add mods</DialogTitle>
          <DialogDescription>
            Mods from the catalog that are not on this server yet. They go to the end of the list;
            nothing is saved until you save the list.
          </DialogDescription>
        </DialogHeader>

        <div className="relative">
          <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            autoFocus
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search by name or Workshop ID…"
            aria-label="Search mods"
            className="pl-9"
          />
        </div>

        <div className="max-h-80 overflow-y-auto rounded-md border border-border">
          {loading ? (
            <div className="flex justify-center p-6">
              <Loader2 className="size-5 animate-spin text-muted-foreground" />
            </div>
          ) : shown.length === 0 ? (
            <p className="p-4 text-sm text-muted-foreground">
              {available.length === 0
                ? "Every mod in the catalog is already on this server."
                : "No mods match the search."}
            </p>
          ) : (
            <ul className="divide-y divide-border">
              <li>
                <label className="flex cursor-pointer items-center gap-3 px-3 py-2 text-xs text-muted-foreground hover:bg-secondary/60">
                  <input type="checkbox" checked={allShownPicked} onChange={toggleShown} />
                  Select all {shown.length} shown
                </label>
              </li>
              {shown.map((m) => (
                <li key={m.id}>
                  <label className="flex cursor-pointer items-center gap-3 px-3 py-2 text-sm hover:bg-secondary/60">
                    <input type="checkbox" checked={picked.has(m.id)} onChange={() => toggle(m.id)} />
                    <span className="min-w-0 flex-1 truncate">{m.name}</span>
                    {!m.downloaded && (
                      <Badge
                        variant="warning"
                        className="shrink-0"
                        title="It can be added, but the server skips it until it has been downloaded."
                      >
                        not downloaded
                      </Badge>
                    )}
                    <span className="shrink-0 font-mono text-xs text-muted-foreground">
                      {m.workshopId}
                    </span>
                  </label>
                </li>
              ))}
            </ul>
          )}
        </div>

        <DialogFooter className="sm:items-center sm:justify-between">
          <div className="flex items-center gap-2">
            <Label htmlFor="add-mods-mode" className="shrink-0 text-xs text-muted-foreground">
              Load as
            </Label>
            <Select
              id="add-mods-mode"
              className="h-8 w-56 text-xs"
              value={mode}
              onChange={(e) => setMode(e.target.value as ModLoadMode)}
            >
              <LoadModeOptions />
            </Select>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button
              disabled={picked.size === 0}
              onClick={() => {
                onAdd(
                  available.filter((m) => picked.has(m.id)),
                  mode,
                );
                onOpenChange(false);
              }}
            >
              <Plus className="size-4" />
              {picked.size === 0
                ? "Add mods"
                : `Add ${picked.size} mod${picked.size === 1 ? "" : "s"}`}
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function ModsTab({ serverId, isFullAdmin }: { serverId: number; isFullAdmin: boolean }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const serverMods = useQuery({
    queryKey: ["serverMods", serverId],
    queryFn: () => api.getServerMods(serverId),
  });
  const allMods = useQuery({ queryKey: ["mods"], queryFn: () => api.getMods() });
  const signatures = useQuery({
    queryKey: ["serverModSignatures", serverId],
    queryFn: () => api.getServerModSignatures(serverId),
  });
  const signatureFor = (m: ServerMod) =>
    m.id !== undefined ? signatures.data?.[String(m.id)] : undefined;

  // null until the server's list has loaded. An empty list and a list that is
  // not there yet must never be confused: saving sends this list, and the
  // server replaces its whole mod list with it.
  const [rows, setRows] = useState<Row[] | null>(null);
  const [customPath, setCustomPath] = useState("");
  const [folderPath, setFolderPath] = useState("");
  const [scanMsg, setScanMsg] = useState<string | null>(null);
  const [saveError, setSaveError] = useState("");
  const [addOpen, setAddOpen] = useState(false);
  const [dragKey, setDragKey] = useState<string | null>(null);
  const [overKey, setOverKey] = useState<string | null>(null);

  const saved = serverMods.data;
  const savedPrint = useMemo(() => (saved ? fingerprint(saved) : null), [saved]);
  const dirty =
    rows !== null && savedPrint !== null && fingerprint(rows.map((r) => r.mod)) !== savedPrint;
  useUnsavedChanges("the mod list", dirty);

  // Take the server's list when it first arrives and whenever it changes there
  // (after a save, a sync from the modset, a change of modset), but not over
  // edits in progress. "Edits in progress" means the rows differ from the
  // server list they were taken from; comparing them with the list that just
  // arrived would call every change made on the server an edit made here.
  const rowsRef = useRef(rows);
  rowsRef.current = rows;
  const takenFrom = useRef<string | null>(null);
  useEffect(() => {
    if (!saved || savedPrint === null) return;
    const current = rowsRef.current;
    const print = current === null ? null : fingerprint(current.map((r) => r.mod));
    if (print === null || print === takenFrom.current || print === savedPrint) {
      takenFrom.current = savedPrint;
      setRows(toRows(saved));
    }
  }, [saved, savedPrint]);

  const edit = (fn: (prev: Row[]) => Row[]) => setRows((prev) => (prev === null ? prev : fn(prev)));
  const editMod = (key: string, fn: (mod: ServerMod) => ServerMod) =>
    edit((prev) => prev.map((r) => (r.key === key ? { ...r, mod: fn(r.mod) } : r)));

  const save = useMutation({
    mutationFn: (mods: ServerMod[]) => api.putServerMods(serverId, mods),
    onError: (err) => {
      const message = err instanceof Error ? err.message : "Failed to save mods";
      setSaveError(message);
      toast.error("The mod list was not saved", message);
    },
    onSuccess: (_data, mods) => {
      setSaveError("");
      toast.success("Mod list saved", "The server folder has been provisioned with it.");
      // What was sent is what is saved now, so the list is no longer "edited"
      // while the fresh copy is on its way.
      queryClient.setQueryData<ServerMod[]>(["serverMods", serverId], mods);
      queryClient.invalidateQueries({ queryKey: ["serverMods", serverId] });
      queryClient.invalidateQueries({ queryKey: ["serverKeys", serverId] });
      queryClient.invalidateQueries({ queryKey: ["serverModSignatures", serverId] });
      queryClient.invalidateQueries({ queryKey: ["launch", serverId] });
      queryClient.invalidateQueries({ queryKey: ["serverModsetDiff", serverId] });
    },
  });

  const onSave = async () => {
    if (rows === null) return;
    if (rows.length === 0 && (saved?.length ?? 0) > 0) {
      const ok = await confirm({
        title: "Remove every mod from this server?",
        description: `The list is empty. Saving it removes all ${saved!.length} mods from the server.`,
        confirmLabel: "Remove all mods",
        destructive: true,
      });
      if (!ok) return;
    }
    save.mutate(rows.map((r) => r.mod));
  };

  const scanFolder = useMutation({
    mutationFn: () => api.discoverLocalMods(folderPath.trim()),
    onSuccess: (data) => {
      const found = data.mods ?? [];
      const existing = new Set(
        (rows ?? [])
          .filter((r) => r.mod.customPath)
          .map((r) => r.mod.customPath!.replace(/[/\\]+$/, "").toLowerCase()),
      );
      const added: ServerMod[] = [];
      for (const f of found) {
        const key = f.path.replace(/[/\\]+$/, "").toLowerCase();
        if (existing.has(key)) continue;
        existing.add(key);
        added.push({
          customPath: f.path,
          label: f.name,
          isServerMod: false,
          optional: false,
          enabled: true,
          source: "custom",
        });
      }
      setScanMsg(
        added.length
          ? `Added ${added.length} mod(s). Save the list to apply.`
          : found.length
            ? "All discovered mods are already in the list."
            : "No mod folders found in that path.",
      );
      if (added.length) edit((prev) => [...prev, ...toRows(added)]);
    },
    onError: (err: Error) => {
      setScanMsg(err.message || "Failed to scan folder");
    },
  });

  const addManaged = (mods: Mod[], mode: ModLoadMode) => {
    edit((prev) => [
      ...prev,
      ...toRows(
        mods.map((mod) =>
          withLoadMode(
            { modId: mod.id, label: mod.name, isServerMod: false, enabled: true, source: "" },
            mode,
          ),
        ),
      ),
    ]);
  };

  const addCustom = () => {
    const path = customPath.trim();
    if (!path) return;
    edit((prev) => [
      ...prev,
      ...toRows([
        {
          customPath: path,
          label: path.split(/[/\\]/).filter(Boolean).pop() ?? "custom",
          isServerMod: false,
          optional: false,
          enabled: true,
          source: "custom",
        },
      ]),
    ]);
    setCustomPath("");
  };

  const sourceLabel = (m: ServerMod) => {
    if (m.modId) return `Workshop #${m.modId}`;
    return m.customPath ?? "Custom";
  };

  const onServer = useMemo(
    () => new Set((rows ?? []).flatMap((r) => (r.mod.modId ? [r.mod.modId] : []))),
    [rows],
  );

  if (serverMods.isError) {
    return (
      <QueryError
        what="this server's mods"
        error={serverMods.error}
        onRetry={() => serverMods.refetch()}
        retrying={serverMods.isFetching}
      />
    );
  }
  if (rows === null) {
    return (
      <div className="flex justify-center py-12">
        <Loader2 className="size-6 animate-spin text-muted-foreground" />
      </div>
    );
  }

  const loaded = rows.filter((r) => r.mod.enabled !== false);

  return (
    <div className="flex flex-col gap-4">
      {isFullAdmin && (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">Custom mods</CardTitle>
            <CardDescription>
              Mods in a folder on the host rather than from the Workshop. Add one by its path, or
              scan a folder for mod subfolders; the folder path itself is not saved. Custom paths
              are mirrored with lowercase names for Linux.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <div className="flex flex-col gap-3 sm:flex-row sm:items-end">
              <div className="flex flex-1 flex-col gap-1">
                <Label htmlFor="mods-custom-path">Custom mod path</Label>
                <Input
                  id="mods-custom-path"
                  value={customPath}
                  onChange={(e) => setCustomPath(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") addCustom();
                  }}
                  placeholder="/path/to/@mod"
                />
              </div>
              <Button variant="outline" onClick={addCustom} disabled={!customPath.trim()}>
                <Plus className="size-3.5" /> Add custom
              </Button>
            </div>
            <div className="flex flex-col gap-3 sm:flex-row sm:items-end">
              <div className="flex flex-1 flex-col gap-1">
                <Label htmlFor="mods-folder-path">Folder to scan</Label>
                <Input
                  id="mods-folder-path"
                  value={folderPath}
                  onChange={(e) => {
                    setFolderPath(e.target.value);
                    setScanMsg(null);
                  }}
                  placeholder="/path/to/mods-root"
                />
              </div>
              <Button
                variant="outline"
                onClick={() => scanFolder.mutate()}
                disabled={scanFolder.isPending || !folderPath.trim()}
              >
                {scanFolder.isPending ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <RefreshCw className="size-3.5" />
                )}
                Scan &amp; add
              </Button>
            </div>
            {scanMsg && <p className="text-xs text-muted-foreground">{scanMsg}</p>}
          </CardContent>
        </Card>
      )}

      <ModsetSync serverId={serverId} listEdited={dirty} />

      <Card>
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
          <div className="flex flex-col gap-1.5">
            <CardTitle className="text-base">Loaded mods</CardTitle>
            <CardDescription>
              Mods load in this order, top first; drag a row by its handle or use the arrows to
              move it. Optional (key only) mods are not loaded: only their .bikey is added, so
              clients may run them. Shield: green = all PBOs signed and key present, yellow =
              bikey missing, red = unsigned PBOs.
              {!isFullAdmin &&
                " A custom mod path names a folder on the host, so only a full admin can add or change one; you can still switch the existing ones on and off."}
            </CardDescription>
            {rows.length > 0 && (
              <div className="flex flex-wrap items-center gap-2 pt-1">
                {(["client", "server", "optional"] as const).map((mode) => (
                  <span key={mode} className="flex items-center gap-1 text-xs text-muted-foreground">
                    <LoadModeBadge mode={mode} />
                    {loaded.filter((r) => modLoadMode(r.mod) === mode).length}
                  </span>
                ))}
              </div>
            )}
          </div>
          <div className="flex shrink-0 flex-col items-end gap-1">
            <div className="flex gap-2">
              <Button size="sm" variant="outline" onClick={() => setAddOpen(true)}>
                <Plus className="size-3.5" /> Add mods
              </Button>
              <Button size="sm" onClick={() => void onSave()} disabled={save.isPending || !dirty}>
                {save.isPending && <Loader2 className="size-3.5 animate-spin" />}
                Save &amp; provision
              </Button>
            </div>
            <p className="text-xs text-muted-foreground">
              {save.isPending ? "Saving…" : dirty ? "Unsaved changes" : "No unsaved changes"}
            </p>
            {saveError && <p className="max-w-xs text-right text-xs text-destructive">{saveError}</p>}
          </div>
        </CardHeader>
        <CardContent>
          {!rows.length ? (
            <p className="text-sm text-muted-foreground">
              No mods on this server. Use Add mods to pick some from the catalog.
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-24">Order</TableHead>
                  <TableHead>Enabled</TableHead>
                  <TableHead>Label</TableHead>
                  <TableHead>Source</TableHead>
                  <TableHead>Load as</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map(({ key, mod: m }, i) => (
                  <TableRow
                    key={key}
                    className={cn(
                      m.enabled === false && "opacity-50",
                      dragKey === key && "opacity-40",
                      overKey === key && dragKey !== key && "bg-secondary",
                    )}
                    onDragOver={(e) => {
                      if (!dragKey) return;
                      e.preventDefault();
                      e.dataTransfer.dropEffect = "move";
                      if (overKey !== key) setOverKey(key);
                    }}
                    onDrop={(e) => {
                      e.preventDefault();
                      const from = rows.findIndex((r) => r.key === dragKey);
                      setDragKey(null);
                      setOverKey(null);
                      if (from >= 0) edit((prev) => moveRow(prev, from, i));
                    }}
                  >
                    <TableCell>
                      <div className="flex items-center gap-0.5">
                        <span
                          className="cursor-grab px-1 text-muted-foreground active:cursor-grabbing"
                          draggable
                          onDragStart={(e) => {
                            e.dataTransfer.effectAllowed = "move";
                            e.dataTransfer.setData("text/plain", key);
                            setDragKey(key);
                          }}
                          onDragEnd={() => {
                            setDragKey(null);
                            setOverKey(null);
                          }}
                          title="Drag to reorder"
                        >
                          <GripVertical className="size-4" />
                        </span>
                        <Button
                          size="sm"
                          variant="ghost"
                          className="size-7 p-0"
                          disabled={i === 0}
                          onClick={() => edit((prev) => moveRow(prev, i, i - 1))}
                          aria-label={`Move ${m.label} up`}
                          title="Move up"
                        >
                          <ChevronUp className="size-3.5" />
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          className="size-7 p-0"
                          disabled={i === rows.length - 1}
                          onClick={() => edit((prev) => moveRow(prev, i, i + 1))}
                          aria-label={`Move ${m.label} down`}
                          title="Move down"
                        >
                          <ChevronDown className="size-3.5" />
                        </Button>
                      </div>
                    </TableCell>
                    <TableCell>
                      <input
                        type="checkbox"
                        checked={m.enabled !== false}
                        aria-label={`Load ${m.label}`}
                        onChange={(e) => editMod(key, (x) => ({ ...x, enabled: e.target.checked }))}
                      />
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center gap-2">
                        {signatureFor(m) && <SignatureBadge report={signatureFor(m)} />}
                        <span>{m.label}</span>
                        {m.pathError && (
                          <Badge variant="destructive" title={m.pathError} className="shrink-0">
                            not used
                          </Badge>
                        )}
                        <LoadModeBadge
                          mode={modLoadMode(m)}
                          // A key-only mod without a usable key gets clients kicked.
                          warn={m.optional && !!signatureFor(m) && signatureFor(m)!.status !== "ok"}
                        />
                      </div>
                    </TableCell>
                    <TableCell className="max-w-[240px] text-xs text-muted-foreground">
                      <div className="truncate">{sourceLabel(m)}</div>
                      {m.pathError && <div className="text-destructive">{m.pathError}</div>}
                    </TableCell>
                    <TableCell className="min-w-[200px]">
                      <Select
                        className="h-8 text-xs"
                        value={modLoadMode(m)}
                        aria-label={`How ${m.label} is loaded`}
                        onChange={(e) =>
                          editMod(key, (x) => withLoadMode(x, e.target.value as ModLoadMode))
                        }
                      >
                        <LoadModeOptions />
                      </Select>
                    </TableCell>
                    <TableCell>
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => edit((prev) => prev.filter((r) => r.key !== key))}
                        aria-label={`Remove ${m.label}`}
                        title="Remove from this server"
                      >
                        <Trash2 className="size-3.5" />
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <AddModsDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        catalog={allMods.data ?? []}
        loading={allMods.isLoading}
        onServer={onServer}
        onAdd={addManaged}
      />
    </div>
  );
}
