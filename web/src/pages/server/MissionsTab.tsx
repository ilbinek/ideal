import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, Download, Loader2, Search, Trash2, Upload } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { copyText } from "@/lib/utils";
import { useConfirm } from "@/components/ui/confirm";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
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
import type { GameServer } from "@/lib/types";

function isPboFile(file: File): boolean {
  return file.name.toLowerCase().endsWith(".pbo");
}

export function MissionsTab({
  serverId,
  srv,
}: {
  serverId: number;
  srv: GameServer;
}) {
  const toast = useToast();
  const confirm = useConfirm();
  const queryClient = useQueryClient();
  const missions = useQuery({
    queryKey: ["missions", serverId],
    queryFn: () => api.listMissions(serverId),
  });
  const fileRef = useRef<HTMLInputElement>(null);
  const [drag, setDrag] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  const [filter, setFilter] = useState("");
  const [copyFullUrl, setCopyFullUrl] = useState(true);

  const httpServe = useMutation({
    mutationFn: (enabled: boolean) => api.setMissionHttpServe(serverId, enabled),
    onSuccess: (res) => {
      queryClient.setQueryData<GameServer>(["servers", serverId], (prev) =>
        prev
          ? {
              ...prev,
              missionHttpServe: res.missionHttpServe,
              missionHttpPath: res.missionHttpPath,
            }
          : prev,
      );
      queryClient.invalidateQueries({ queryKey: ["servers", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers"] });
      toast.success(
        res.missionHttpServe
          ? "HTTP mission serving enabled"
          : "HTTP mission serving disabled",
      );
    },
    onError: (e) =>
      toast.error(
        "Failed to update HTTP serving",
        e instanceof ApiError ? e.message : undefined,
      ),
  });

  const missionHttpPath = srv.missionHttpPath || `dl/${srv.slug}/missions/`;
  const missionHttpUrl = `${window.location.origin}/${missionHttpPath.replace(/^\//, "")}`;
  const missionHttpCopyValue = copyFullUrl ? missionHttpUrl : missionHttpPath;

  const missionNames = useMemo(
    () => new Set((missions.data ?? []).map((m) => m.name)),
    [missions.data],
  );

  const filteredMissions = useMemo(() => {
    const list = missions.data ?? [];
    const q = filter.trim().toLowerCase();
    if (!q) return list;
    return list.filter((m) => m.name.toLowerCase().includes(q));
  }, [missions.data, filter]);

  useEffect(() => {
    setSelected((prev) => {
      let changed = false;
      const next = new Set<string>();
      for (const name of prev) {
        if (missionNames.has(name)) next.add(name);
        else changed = true;
      }
      return changed || next.size !== prev.size ? next : prev;
    });
  }, [missionNames]);

  const visibleNames = filteredMissions.map((m) => m.name);
  const allSelected =
    visibleNames.length > 0 && visibleNames.every((n) => selected.has(n));
  const someSelected =
    visibleNames.some((n) => selected.has(n)) && !allSelected;

  const toggleOne = (name: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });
  };

  const toggleAll = () => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (allSelected) {
        for (const name of visibleNames) next.delete(name);
      } else {
        for (const name of visibleNames) next.add(name);
      }
      return next;
    });
  };

  const upload = useMutation({
    mutationFn: async (files: File[]) => {
      let ok = 0;
      const failed: string[] = [];
      for (const file of files) {
        try {
          await api.uploadMission(serverId, file);
          ok++;
        } catch (e) {
          failed.push(
            `${file.name}${e instanceof ApiError ? `: ${e.message}` : ""}`,
          );
        }
      }
      return { ok, failed };
    },
    onSuccess: (res) => {
      queryClient.invalidateQueries({ queryKey: ["missions", serverId] });
      if (res.failed.length === 0) {
        toast.success(
          res.ok === 1 ? "Mission uploaded" : `Uploaded ${res.ok} missions`,
        );
      } else if (res.ok === 0) {
        toast.error("Upload failed", res.failed.join("; "));
      } else {
        toast.error(
          `Uploaded ${res.ok}, failed ${res.failed.length}`,
          res.failed.join("; "),
        );
      }
    },
    onError: (e) =>
      toast.error("Upload failed", e instanceof ApiError ? e.message : undefined),
  });

  const remove = useMutation({
    mutationFn: (name: string) => api.deleteMission(serverId, name),
    onSuccess: (_data, name) => {
      setSelected((prev) => {
        if (!prev.has(name)) return prev;
        const next = new Set(prev);
        next.delete(name);
        return next;
      });
      queryClient.invalidateQueries({ queryKey: ["missions", serverId] });
      toast.success("Mission deleted");
    },
    onError: (e) =>
      toast.error("Delete failed", e instanceof ApiError ? e.message : undefined),
  });

  const removeMany = useMutation({
    mutationFn: (names: string[]) => api.deleteMissions(serverId, names),
    onSuccess: (res) => {
      setSelected(new Set());
      queryClient.invalidateQueries({ queryKey: ["missions", serverId] });
      if (res.failed.length === 0) {
        toast.success(
          res.deleted.length === 1
            ? "Mission deleted"
            : `Deleted ${res.deleted.length} missions`,
        );
      } else if (res.deleted.length === 0) {
        toast.error(
          "Delete failed",
          res.failed.map((f) => `${f.name}: ${f.error}`).join("; "),
        );
      } else {
        toast.error(
          `Deleted ${res.deleted.length}, failed ${res.failed.length}`,
          res.failed.map((f) => `${f.name}: ${f.error}`).join("; "),
        );
      }
    },
    onError: (e) =>
      toast.error("Delete failed", e instanceof ApiError ? e.message : undefined),
  });

  const downloadOne = useMutation({
    mutationFn: (name: string) => api.downloadMission(serverId, name),
    onError: (e) =>
      toast.error("Download failed", e instanceof ApiError ? e.message : undefined),
  });

  const downloadMany = useMutation({
    mutationFn: async (names: string[]) => {
      const failed: string[] = [];
      for (const name of names) {
        try {
          await api.downloadMission(serverId, name);
        } catch (e) {
          failed.push(`${name}${e instanceof ApiError ? `: ${e.message}` : ""}`);
        }
      }
      return { ok: names.length - failed.length, failed };
    },
    onSuccess: (res) => {
      if (res.failed.length === 0) {
        toast.success(
          res.ok === 1 ? "Download started" : `Downloading ${res.ok} missions`,
        );
      } else if (res.ok === 0) {
        toast.error("Download failed", res.failed.join("; "));
      } else {
        toast.error(
          `Downloaded ${res.ok}, failed ${res.failed.length}`,
          res.failed.join("; "),
        );
      }
    },
    onError: (e) =>
      toast.error("Download failed", e instanceof ApiError ? e.message : undefined),
  });

  const uploadPbos = (list: FileList | File[]) => {
    const files = Array.from(list).filter(isPboFile);
    if (files.length === 0) {
      toast.error("No .pbo files selected");
      return;
    }
    upload.mutate(files);
  };

  const onDrop = (e: React.DragEvent) => {
    e.preventDefault();
    setDrag(false);
    uploadPbos(e.dataTransfer.files);
  };

  const busy =
    upload.isPending ||
    remove.isPending ||
    removeMany.isPending ||
    downloadOne.isPending ||
    downloadMany.isPending;

  const selectedList = Array.from(selected);

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="text-base">HTTP mission download</CardTitle>
          <CardDescription>
            Serve mission .pbo files over HTTP so Arma clients can download them
            faster. Paste into{" "}
            <code className="text-xs">missionHTTPDownloadBaseURL</code> in
            server.cfg. Uncheck “Include host” if you use a reverse proxy and
            only need the path suffix.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <label className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              className="size-4 rounded border-input"
              checked={!!srv.missionHttpServe}
              disabled={httpServe.isPending}
              onChange={(e) => httpServe.mutate(e.target.checked)}
            />
            Enable public HTTP mission serving
          </label>
          <label className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              className="size-4 rounded border-input"
              checked={copyFullUrl}
              onChange={(e) => setCopyFullUrl(e.target.checked)}
            />
            Include host in copied URL
          </label>
          <div className="flex flex-wrap items-center gap-2">
            <code className="rounded bg-muted px-2 py-1 text-sm break-all">
              {missionHttpCopyValue}
            </code>
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => {
                void copyText(missionHttpCopyValue)
                  .then(() =>
                    toast.success(copyFullUrl ? "URL copied" : "Path copied"),
                  )
                  .catch(() =>
                    toast.error(
                      copyFullUrl ? "Failed to copy URL" : "Failed to copy path",
                    ),
                  );
              }}
            >
              <Copy className="size-3.5" /> Copy
            </Button>
          </div>
        </CardContent>
      </Card>

      <div
        className={`flex flex-col items-center justify-center gap-2 rounded-lg border-2 border-dashed p-8 transition-colors ${
          drag ? "border-primary bg-primary/5" : "border-border"
        }`}
        onDragOver={(e) => {
          e.preventDefault();
          setDrag(true);
        }}
        onDragLeave={() => setDrag(false)}
        onDrop={onDrop}
      >
        <Upload className="size-8 text-muted-foreground" />
        <p className="text-sm text-muted-foreground">Drop .pbo files here or</p>
        <input
          ref={fileRef}
          type="file"
          accept=".pbo"
          multiple
          className="hidden"
          onChange={(e) => {
            if (e.target.files?.length) uploadPbos(e.target.files);
            e.target.value = "";
          }}
        />
        <Button
          size="sm"
          variant="outline"
          disabled={upload.isPending}
          onClick={() => fileRef.current?.click()}
        >
          {upload.isPending ? (
            <>
              <Loader2 className="size-4 animate-spin" />
              Uploading…
            </>
          ) : (
            "Choose files"
          )}
        </Button>
      </div>

      <Card>
        <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 space-y-0">
          <CardTitle className="text-base">Missions</CardTitle>
          {selected.size > 0 && (
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-sm text-muted-foreground">
                {selected.size} selected
              </span>
              <Button
                size="sm"
                variant="outline"
                disabled={busy}
                onClick={() => downloadMany.mutate(selectedList)}
              >
                {downloadMany.isPending ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <Download className="size-3.5" />
                )}
                Download
              </Button>
              <Button
                size="sm"
                variant="destructive"
                disabled={busy}
                onClick={async () => {
                  const what = `${selected.size} mission${selected.size === 1 ? "" : "s"}`;
                  const ok = await confirm({
                    title: `Delete ${what}?`,
                    confirmLabel: `Delete ${what}`,
                    destructive: true,
                  });
                  if (ok) removeMany.mutate(selectedList);
                }}
              >
                {removeMany.isPending ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <Trash2 className="size-3.5" />
                )}
                Delete
              </Button>
            </div>
          )}
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="relative">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
            <Input
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder="Filter missions…"
              className="pl-8"
              aria-label="Filter missions"
            />
          </div>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-10">
                  <input
                    type="checkbox"
                    className="size-4 rounded border-input"
                    checked={allSelected}
                    ref={(el) => {
                      if (el) el.indeterminate = someSelected;
                    }}
                    disabled={!visibleNames.length || busy}
                    onChange={toggleAll}
                    aria-label="Select all visible missions"
                  />
                </TableHead>
                <TableHead>Name</TableHead>
                <TableHead>Size</TableHead>
                <TableHead className="text-right">Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filteredMissions.map((m) => {
                const checked = selected.has(m.name);
                return (
                  <TableRow key={m.name} data-state={checked ? "selected" : undefined}>
                    <TableCell>
                      <input
                        type="checkbox"
                        className="size-4 rounded border-input"
                        checked={checked}
                        disabled={busy}
                        onChange={() => toggleOne(m.name)}
                        aria-label={`Select ${m.name}`}
                      />
                    </TableCell>
                    <TableCell className="font-medium">{m.name}</TableCell>
                    <TableCell>{(m.size / 1024 / 1024).toFixed(2)} MB</TableCell>
                    <TableCell className="text-right">
                      <div className="flex justify-end gap-1">
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={busy}
                          onClick={() => downloadOne.mutate(m.name)}
                          aria-label={`Download ${m.name}`}
                        >
                          <Download className="size-3.5" />
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={busy}
                          onClick={async () => {
                            const ok = await confirm({
                              title: `Delete ${m.name}?`,
                              confirmLabel: "Delete mission",
                              destructive: true,
                            });
                            if (ok) remove.mutate(m.name);
                          }}
                          aria-label={`Delete ${m.name}`}
                        >
                          <Trash2 className="size-3.5" />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
              {!missions.data?.length && (
                <TableRow>
                  <TableCell colSpan={4} className="text-muted-foreground">
                    No missions uploaded.
                  </TableCell>
                </TableRow>
              )}
              {!!missions.data?.length && !filteredMissions.length && (
                <TableRow>
                  <TableCell colSpan={4} className="text-muted-foreground">
                    No missions match “{filter.trim()}”.
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </CardContent>
      </Card>
    </div>
  );
}
