import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, Loader2, MonitorSmartphone, RefreshCw, Server, Trash2 } from "lucide-react";
import { api } from "@/lib/api";
import { SignatureBadge } from "@/components/SignatureBadge";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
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
import type { ServerMod } from "@/lib/types";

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

export function ModsTab({ serverId, isFullAdmin }: { serverId: number; isFullAdmin: boolean }) {
  const queryClient = useQueryClient();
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

  const [mods, setMods] = useState<ServerMod[]>([]);
  const [customPath, setCustomPath] = useState("");
  const [folderPath, setFolderPath] = useState("");
  const [scanMsg, setScanMsg] = useState<string | null>(null);
  const [saveError, setSaveError] = useState("");

  useEffect(() => {
    if (serverMods.data) setMods(serverMods.data);
  }, [serverMods.data]);

  const save = useMutation({
    mutationFn: () => api.putServerMods(serverId, mods),
    onError: (err) => {
      setSaveError(err instanceof Error ? err.message : "Failed to save mods");
    },
    onSuccess: () => {
      setSaveError("");
      queryClient.invalidateQueries({ queryKey: ["serverMods", serverId] });
      queryClient.invalidateQueries({ queryKey: ["serverKeys", serverId] });
      queryClient.invalidateQueries({ queryKey: ["serverModSignatures", serverId] });
      queryClient.invalidateQueries({ queryKey: ["launch", serverId] });
    },
  });

  const scanFolder = useMutation({
    mutationFn: () => api.discoverLocalMods(folderPath.trim()),
    onSuccess: (data) => {
      const found = data.mods ?? [];
      setMods((prev) => {
        const existing = new Set(
          prev
            .filter((m) => m.customPath)
            .map((m) => m.customPath!.replace(/[/\\]+$/, "").toLowerCase()),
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
            ? `Added ${added.length} mod(s). Save & provision to apply.`
            : found.length
              ? "All discovered mods are already in the list."
              : "No mod folders found in that path.",
        );
        return added.length ? [...prev, ...added] : prev;
      });
    },
    onError: (err: Error) => {
      setScanMsg(err.message || "Failed to scan folder");
    },
  });

  const addManaged = (modId: number) => {
    const mod = allMods.data?.find((m) => m.id === modId);
    if (!mod) return;
    setMods((prev) => [
      ...prev,
      { modId, label: mod.name, isServerMod: false, optional: false, enabled: true, source: "" },
    ]);
  };

  const addCustom = () => {
    if (!customPath.trim()) return;
    setMods((prev) => [
      ...prev,
      {
        customPath: customPath.trim(),
        label: customPath.split(/[/\\]/).pop() ?? "custom",
        isServerMod: false,
        optional: false,
        enabled: true,
        source: "custom",
      },
    ]);
    setCustomPath("");
  };

  const sourceLabel = (m: ServerMod) => {
    if (m.modId) return `Workshop #${m.modId}`;
    return m.customPath ?? "Custom";
  };

  return (
    <div className="flex flex-col gap-4">
      {isFullAdmin && (
      <Card>
        <CardHeader>
          <CardTitle className="text-base">Add from folder</CardTitle>
          <CardDescription>
            Scan a directory for Arma mod subfolders and add them to the list. The folder path
            is not saved — only the individual mods you keep.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-end">
            <div className="flex flex-1 flex-col gap-1">
              <Label>Folder path</Label>
              <Input
                value={folderPath}
                onChange={(e) => {
                  setFolderPath(e.target.value);
                  setScanMsg(null);
                }}
                placeholder="/path/to/mods-root"
              />
            </div>
            <Button
              onClick={() => scanFolder.mutate()}
              disabled={scanFolder.isPending || !folderPath.trim()}
            >
              {scanFolder.isPending ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <RefreshCw className="size-3.5" />
              )}
              Scan & add
            </Button>
          </div>
          {scanMsg && <p className="text-xs text-muted-foreground">{scanMsg}</p>}
        </CardContent>
      </Card>
      )}

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Add mods</CardTitle>
          <CardDescription>
            {isFullAdmin
              ? "Workshop downloads or a single custom mod path. Custom paths are mirrored with lowercase names for Linux."
              : "Workshop downloads. A custom mod path names a folder on the host, so only a full admin can add or change one; you can still switch the existing ones on and off."}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3 sm:flex-row sm:items-end">
          <div className="flex flex-1 flex-col gap-1">
            <Label>Managed mod</Label>
            <select
              className="rounded-md border border-input bg-background px-3 py-2 text-sm"
              defaultValue=""
              onChange={(e) => {
                if (e.target.value) addManaged(parseInt(e.target.value, 10));
                e.target.value = "";
              }}
            >
              <option value="">Select...</option>
              {allMods.data
                ?.filter((m) => m.downloaded)
                .map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name}
                  </option>
                ))}
            </select>
          </div>
          {isFullAdmin && (
            <>
              <div className="flex flex-[2] flex-col gap-1">
                <Label>Custom mod path</Label>
                <Input
                  value={customPath}
                  onChange={(e) => setCustomPath(e.target.value)}
                  placeholder="/path/to/mod"
                />
              </div>
              <Button variant="outline" onClick={addCustom}>
                Add custom
              </Button>
            </>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="flex flex-row items-center justify-between">
          <div className="flex flex-col gap-1.5">
            <CardTitle className="text-base">Loaded mods</CardTitle>
            <CardDescription>
              Optional (key only) mods are not loaded — only their .bikey is added so clients
              may run them. Shield: green = all PBOs signed and key present, yellow = bikey
              missing, red = unsigned PBOs.
            </CardDescription>
            {mods.length > 0 && (
              <div className="flex flex-wrap items-center gap-2 pt-1">
                {(["client", "server", "optional"] as const).map((mode) => (
                  <span key={mode} className="flex items-center gap-1 text-xs text-muted-foreground">
                    <LoadModeBadge mode={mode} />
                    {mods.filter((m) => m.enabled !== false && modLoadMode(m) === mode).length}
                  </span>
                ))}
              </div>
            )}
          </div>
          <div className="flex flex-col items-end gap-1">
            <Button size="sm" onClick={() => save.mutate()} disabled={save.isPending}>
              Save & provision
            </Button>
            {saveError && <p className="max-w-xs text-right text-xs text-destructive">{saveError}</p>}
          </div>
        </CardHeader>
        <CardContent>
          {!mods.length ? (
            <p className="text-sm text-muted-foreground">No mods configured.</p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Enabled</TableHead>
                  <TableHead>Label</TableHead>
                  <TableHead>Source</TableHead>
                  <TableHead>Load as</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {mods.map((m, i) => (
                  <TableRow
                    key={i}
                    className={m.enabled === false ? "opacity-50" : undefined}
                  >
                    <TableCell>
                      <input
                        type="checkbox"
                        checked={m.enabled !== false}
                        onChange={(e) =>
                          setMods((prev) =>
                            prev.map((x, j) =>
                              j === i ? { ...x, enabled: e.target.checked } : x,
                            ),
                          )
                        }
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
                        onChange={(e) =>
                          setMods((prev) =>
                            prev.map((x, j) =>
                              j === i ? withLoadMode(x, e.target.value as ModLoadMode) : x,
                            ),
                          )
                        }
                      >
                        <option value="client">Client &amp; server (-mod)</option>
                        <option value="server">Server only (-serverMod)</option>
                        <option value="optional">Optional (key only)</option>
                      </Select>
                    </TableCell>
                    <TableCell>
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => setMods((prev) => prev.filter((_, j) => j !== i))}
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
    </div>
  );
}
