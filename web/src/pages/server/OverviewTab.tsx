import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, Loader2, RefreshCw } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { copyText } from "@/lib/utils";
import { useUnsavedChanges } from "@/hooks/useUnsavedChanges";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { LiveMetricsCard } from "./metrics";
import { ServerDisk } from "./ServerDisk";
import { useServers } from "@/hooks/useServers";
import { AgentCard } from "./AgentCard";

function formatAffinityLabel(cpus: number[]): string {
  if (!cpus.length) return "Not pinned (all cores)";
  const sorted = [...cpus].sort((a, b) => a - b);
  const ranges: string[] = [];
  let start = sorted[0];
  let prev = sorted[0];
  for (let i = 1; i <= sorted.length; i++) {
    const cur = sorted[i];
    if (cur === prev + 1) {
      prev = cur;
      continue;
    }
    ranges.push(start === prev ? String(start) : `${start}–${prev}`);
    start = cur;
    prev = cur;
  }
  return `Cores ${ranges.join(", ")}`;
}

export function OverviewTab({
  serverId,
  srv,
  isFullAdmin,
}: {
  serverId: number;
  srv: {
    name: string;
    branchId: number;
    modsetId?: number;
    gamePort: number;
    steamPort: number;
    profileName: string;
    serverBinary: string;
    extraLaunchParams: string;
    enabledCdlcs?: string[];
    cpuAffinity?: number[];
    memoryLimitMB?: number;
  };
  isFullAdmin: boolean;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const { statusFor } = useServers();
  const live = statusFor(serverId);
  const branches = useQuery({ queryKey: ["branches"], queryFn: () => api.getBranches() });
  const modsets = useQuery({ queryKey: ["modsets"], queryFn: () => api.getModsets() });
  const servers = useQuery({ queryKey: ["servers"], queryFn: () => api.getServers() });
  const topology = useQuery({
    queryKey: ["cpuTopology"],
    queryFn: () => api.getCpuTopology(),
    enabled: isFullAdmin,
  });
  const launch = useQuery({
    queryKey: ["launch", serverId],
    queryFn: () => api.getLaunchPreview(serverId),
  });

  const [name, setName] = useState(srv.name);
  const [branchId, setBranchId] = useState(String(srv.branchId));
  const [modsetId, setModsetId] = useState(srv.modsetId ? String(srv.modsetId) : "none");
  const [gamePort, setGamePort] = useState(String(srv.gamePort));
  const [steamPort, setSteamPort] = useState(String(srv.steamPort));
  const [profileName, setProfileName] = useState(srv.profileName);
  const [serverBinary, setServerBinary] = useState(srv.serverBinary ?? "");
  const [extra, setExtra] = useState(srv.extraLaunchParams);
  const [enabledCdlcs, setEnabledCdlcs] = useState<string[]>(srv.enabledCdlcs ?? []);
  const [cpuAffinity, setCpuAffinity] = useState<number[]>(srv.cpuAffinity ?? []);
  const [memoryLimitMB, setMemoryLimitMB] = useState(
    srv.memoryLimitMB && srv.memoryLimitMB > 0 ? String(srv.memoryLimitMB) : "",
  );
  const [saveError, setSaveError] = useState("");

  const branchIdNum = parseInt(branchId, 10);
  const binaries = useQuery({
    queryKey: ["branchBinaries", branchIdNum],
    queryFn: () => api.getBranchBinaries(branchIdNum),
    enabled: Number.isFinite(branchIdNum) && branchIdNum > 0,
  });
  const cdlcs = useQuery({
    queryKey: ["cdlcs"],
    queryFn: () => api.getCdlcs(),
  });

  useEffect(() => {
    setModsetId(srv.modsetId ? String(srv.modsetId) : "none");
  }, [srv.modsetId]);

  useEffect(() => {
    setServerBinary(srv.serverBinary ?? "");
  }, [srv.serverBinary]);

  // These two follow the saved values, not the arrays that hold them: every
  // refresh of the server brings new arrays, and resetting on each of those
  // would throw away a choice that is being made.
  const savedCdlcs = (srv.enabledCdlcs ?? []).join(",");
  useEffect(() => {
    setEnabledCdlcs(savedCdlcs ? savedCdlcs.split(",") : []);
  }, [savedCdlcs]);

  const savedAffinity = (srv.cpuAffinity ?? []).join(",");
  useEffect(() => {
    setCpuAffinity(savedAffinity ? savedAffinity.split(",").map(Number) : []);
  }, [savedAffinity]);

  useEffect(() => {
    setMemoryLimitMB(srv.memoryLimitMB && srv.memoryLimitMB > 0 ? String(srv.memoryLimitMB) : "");
  }, [srv.memoryLimitMB]);

  const takenByOther = useMemo(() => {
    const map = new Map<number, string>();
    for (const s of servers.data ?? []) {
      if (s.id === serverId) continue;
      for (const c of s.cpuAffinity ?? []) {
        map.set(c, s.name);
      }
    }
    return map;
  }, [servers.data, serverId]);

  const togglePair = (pair: number[]) => {
    const sortedPair = [...pair].sort((a, b) => a - b);
    const allSelected = sortedPair.every((c) => cpuAffinity.includes(c));
    if (allSelected) {
      setCpuAffinity((prev) => prev.filter((c) => !sortedPair.includes(c)));
      return;
    }
    for (const c of sortedPair) {
      const owner = takenByOther.get(c);
      if (owner) {
        setSaveError(`Core ${c} is already assigned to ${owner}`);
        return;
      }
    }
    setSaveError("");
    setCpuAffinity((prev) =>
      [...new Set([...prev, ...sortedPair])].sort((a, b) => a - b),
    );
  };

  const savedMemory = srv.memoryLimitMB && srv.memoryLimitMB > 0 ? String(srv.memoryLimitMB) : "";
  const dirty =
    name !== srv.name ||
    branchId !== String(srv.branchId) ||
    modsetId !== (srv.modsetId ? String(srv.modsetId) : "none") ||
    gamePort !== String(srv.gamePort) ||
    steamPort !== String(srv.steamPort) ||
    profileName !== srv.profileName ||
    serverBinary !== (srv.serverBinary ?? "") ||
    extra !== srv.extraLaunchParams ||
    [...enabledCdlcs].sort().join(",") !== [...(srv.enabledCdlcs ?? [])].sort().join(",") ||
    (isFullAdmin &&
      ([...cpuAffinity].sort((a, b) => a - b).join(",") !==
        [...(srv.cpuAffinity ?? [])].sort((a, b) => a - b).join(",") ||
        memoryLimitMB.trim() !== savedMemory));
  useUnsavedChanges("the server settings", dirty);

  const save = useMutation({
    mutationFn: () => {
      let mem = 0;
      if (isFullAdmin) {
        const raw = memoryLimitMB.trim();
        if (raw !== "") {
          mem = parseInt(raw, 10);
          if (!Number.isFinite(mem) || mem < 0) {
            return Promise.reject(new Error("Memory limit must be empty (unlimited) or a positive number of MB"));
          }
        }
      }
      return api.updateServer(serverId, {
        name,
        branchId: parseInt(branchId, 10),
        modsetId: modsetId !== "none" ? parseInt(modsetId, 10) : null,
        gamePort: parseInt(gamePort, 10),
        steamPort: parseInt(steamPort, 10),
        profileName,
        serverBinary,
        extraLaunchParams: extra,
        enabledCdlcs,
        ...(isFullAdmin ? { cpuAffinity, memoryLimitMB: mem } : {}),
      });
    },
    onSuccess: () => {
      setSaveError("");
      toast.success("Server settings saved");
      queryClient.invalidateQueries({ queryKey: ["servers", serverId] });
      queryClient.invalidateQueries({ queryKey: ["servers"] });
      queryClient.invalidateQueries({ queryKey: ["serverMods", serverId] });
      queryClient.invalidateQueries({ queryKey: ["serverKeys", serverId] });
      queryClient.invalidateQueries({ queryKey: ["launch", serverId] });
      queryClient.invalidateQueries({ queryKey: ["headless", serverId] });
    },
    onError: (err) => {
      const message =
        err instanceof ApiError || err instanceof Error ? err.message : "Failed to save";
      setSaveError(message);
      toast.error("The server settings were not saved", message);
    },
  });

  const provision = useMutation({
    mutationFn: () => api.provisionServer(serverId),
    onSuccess: () => {
      toast.success("Server folder provisioned", "Mods, keys and links have been rebuilt.");
      queryClient.invalidateQueries({ queryKey: ["serverKeys", serverId] });
      queryClient.invalidateQueries({ queryKey: ["launch", serverId] });
    },
    onError: (err) =>
      toast.error("Provisioning failed", err instanceof Error ? err.message : undefined),
  });

  const binaryOptions = binaries.data?.binaries ?? [];
  const preferredBinary = binaries.data?.preferred ?? "";
  const pairs = topology.data?.pairs ?? [];

  return (
    <div className="flex flex-col gap-4">
      <LiveMetricsCard serverId={serverId} />

      <div className="grid gap-4 lg:grid-cols-2">
      <Card>
        <CardHeader>
          <CardTitle className="text-base">Settings</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-col gap-1">
            <Label>Name</Label>
            <Input value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="flex flex-col gap-1">
            <Label>Branch</Label>
            <select
              className="rounded-md border border-input bg-background px-3 py-2 text-sm"
              value={branchId}
              onChange={(e) => setBranchId(e.target.value)}
            >
              {branches.data?.map((b) => (
                <option key={b.id} value={b.id}>
                  {b.name}
                </option>
              ))}
            </select>
            <p className="text-xs text-muted-foreground">
              Branch files are versioned: running servers keep their pinned generation; new starts use
              the latest install.
            </p>
          </div>
          <div className="flex flex-col gap-1">
            <Label>Server binary</Label>
            <select
              className="rounded-md border border-input bg-background px-3 py-2 text-sm"
              value={serverBinary}
              onChange={(e) => setServerBinary(e.target.value)}
            >
              <option value="">
                Auto{preferredBinary ? ` (${preferredBinary})` : " (prefer 64-bit)"}
              </option>
              {binaryOptions.map((b) => (
                <option key={b} value={b}>
                  {b}
                </option>
              ))}
              {serverBinary && !binaryOptions.includes(serverBinary) && (
                <option value={serverBinary}>{serverBinary} (missing)</option>
              )}
            </select>
            <p className="text-xs text-muted-foreground">
              Executables found in the branch install. Auto prefers arma3server_x64.
            </p>
          </div>
          <div className="flex flex-col gap-1">
            <Label>Modset</Label>
            <select
              className="rounded-md border border-input bg-background px-3 py-2 text-sm"
              value={modsetId}
              onChange={(e) => setModsetId(e.target.value)}
            >
              <option value="none">None</option>
              {modsets.data?.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </select>
            <p className="text-xs text-muted-foreground">
              Changing the modset reloads workshop mods from that modset on save (local mods are kept).
            </p>
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div className="flex flex-col gap-1">
              <Label>Game port</Label>
              <Input value={gamePort} onChange={(e) => setGamePort(e.target.value)} />
            </div>
            <div className="flex flex-col gap-1">
              <Label>Steam port</Label>
              <Input value={steamPort} onChange={(e) => setSteamPort(e.target.value)} />
            </div>
          </div>
          <div className="flex flex-col gap-1">
            <Label>Profile name</Label>
            <Input value={profileName} onChange={(e) => setProfileName(e.target.value)} />
            <p className="text-xs text-muted-foreground">
              Becomes a folder under profiles/, so no slashes and no dot at the start or end.
            </p>
          </div>
          <div className="flex flex-col gap-1">
            <Label>Extra launch params</Label>
            <Input value={extra} onChange={(e) => setExtra(e.target.value)} placeholder="-nosound" />
            <p className="text-xs text-muted-foreground">
              {isFullAdmin
                ? "-bepath must stay inside this server's folder."
                : "Tuning switches such as -limitFPS=60, -autoInit or -enableHT can be set here. Parameters that name a file or folder (-mod, -profiles, -bepath and the like) need a full admin."}
            </p>
          </div>
          <div className="flex flex-col gap-2">
            <Label>Creator DLCs</Label>
            {!cdlcs.data?.installed ? (
              <p className="text-xs text-muted-foreground">
                Install the{" "}
                <Link to="/branches" className="underline underline-offset-2">
                  Creator DLC
                </Link>{" "}
                branch to enable cDLC packs on this server.
              </p>
            ) : (
              <div className="flex flex-col gap-1.5">
                {cdlcs.data.items.map((item) => {
                  const checked = enabledCdlcs.includes(item.code);
                  return (
                    <label
                      key={item.code}
                      className={`flex items-center gap-2 text-sm ${
                        item.available ? "cursor-pointer" : "cursor-not-allowed opacity-50"
                      }`}
                    >
                      <input
                        type="checkbox"
                        className="size-4 rounded border-input"
                        checked={checked}
                        disabled={!item.available}
                        onChange={(e) => {
                          setEnabledCdlcs((prev) =>
                            e.target.checked
                              ? [...prev, item.code]
                              : prev.filter((c) => c !== item.code),
                          );
                        }}
                      />
                      <span>
                        {item.name}{" "}
                        <span className="text-muted-foreground">({item.code})</span>
                      </span>
                    </label>
                  );
                })}
                <p className="text-xs text-muted-foreground">
                  Enabled packs are symlinked from the Creator DLC branch and prepended to -mod=.
                </p>
              </div>
            )}
          </div>

          <div className="flex flex-col gap-2 border-t border-border pt-3">
            <Label>CPU affinity</Label>
            <p className="text-xs text-muted-foreground">
              {formatAffinityLabel(cpuAffinity)}. Headless clients use the same cores. Empty means
              no pinning.
            </p>
            {isFullAdmin ? (
              <>
                {topology.isLoading ? (
                  <Loader2 className="size-4 animate-spin text-muted-foreground" />
                ) : (
                  <div className="flex flex-wrap gap-2">
                    {pairs.map((pair) => {
                      const sorted = [...pair].sort((a, b) => a - b);
                      const selected = sorted.every((c) => cpuAffinity.includes(c));
                      const blocked = sorted.some(
                        (c) => takenByOther.has(c) && !cpuAffinity.includes(c),
                      );
                      const owner = sorted
                        .map((c) => takenByOther.get(c))
                        .find(Boolean);
                      const label =
                        sorted.length === 1
                          ? String(sorted[0])
                          : `${sorted[0]}–${sorted[sorted.length - 1]}`;
                      return (
                        <button
                          key={sorted.join("-")}
                          type="button"
                          disabled={blocked && !selected}
                          title={
                            blocked && !selected
                              ? `Used by ${owner}`
                              : `Toggle HT pair ${label}`
                          }
                          onClick={() => togglePair(sorted)}
                          className={`rounded-md border px-2.5 py-1.5 font-mono text-xs transition-colors ${
                            selected
                              ? "border-foreground bg-foreground text-background"
                              : blocked
                                ? "cursor-not-allowed border-border opacity-40"
                                : "border-input bg-background hover:bg-muted"
                          }`}
                        >
                          {label}
                          {blocked && !selected ? " · taken" : ""}
                        </button>
                      );
                    })}
                  </div>
                )}
                {cpuAffinity.length > 0 && (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    className="self-start"
                    onClick={() => setCpuAffinity([])}
                  >
                    Clear affinity
                  </Button>
                )}
              </>
            ) : (
              <p className="text-sm text-muted-foreground">
                Assigned by admin — {formatAffinityLabel(cpuAffinity ?? [])}
              </p>
            )}
          </div>

          <div className="flex flex-col gap-2 border-t border-border pt-3">
            <Label>Max RAM</Label>
            <p className="text-xs text-muted-foreground">
              Shared commit limit for this dedicated server and its headless clients. Empty =
              unlimited. Takes effect on next start. Exceeding the limit typically crashes the
              process.
            </p>
            {isFullAdmin ? (
              <div className="flex items-center gap-2">
                <Input
                  type="number"
                  min={256}
                  step={256}
                  className="max-w-[10rem]"
                  value={memoryLimitMB}
                  onChange={(e) => setMemoryLimitMB(e.target.value)}
                  placeholder="Unlimited"
                />
                <span className="text-sm text-muted-foreground">MB</span>
                {memoryLimitMB.trim() !== "" && (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => setMemoryLimitMB("")}
                  >
                    Clear
                  </Button>
                )}
              </div>
            ) : (
              <p className="text-sm text-muted-foreground">
                {srv.memoryLimitMB && srv.memoryLimitMB > 0
                  ? `${srv.memoryLimitMB} MB`
                  : "Unlimited"}
              </p>
            )}
          </div>

          {saveError && (
            <p className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {saveError}
            </p>
          )}
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" onClick={() => save.mutate()} disabled={save.isPending || !dirty}>
              {save.isPending && <Loader2 className="size-3.5 animate-spin" />}
              Save
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => provision.mutate()}
              disabled={provision.isPending}
              title="Rebuild the server folder's mods, keys and links from the saved settings"
            >
              {provision.isPending ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <RefreshCw className="size-3.5" />
              )}
              Re-provision
            </Button>
            <span className="text-xs text-muted-foreground">
              {save.isPending ? "Saving…" : dirty ? "Unsaved changes" : "No unsaved changes"}
            </span>
          </div>
        </CardContent>
      </Card>

      <AgentCard serverId={serverId} live={live} />

      <ServerDisk serverId={serverId} />

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Launch command</CardTitle>
          <CardDescription>Preview of the command used when starting the server.</CardDescription>
        </CardHeader>
        <CardContent>
          <pre className="overflow-x-auto rounded-md bg-muted p-3 text-xs">
            {launch.data?.command ?? "Loading..."}
          </pre>
          {launch.data && (
            <Button
              size="sm"
              variant="outline"
              className="mt-2"
              onClick={() => {
                void copyText(launch.data!.command);
              }}
            >
              <Copy className="size-3.5" /> Copy
            </Button>
          )}
        </CardContent>
      </Card>
      </div>
    </div>
  );
}
