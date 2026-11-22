import type {
  AppLogLine,
  AppUpdateStatus,
  AppUser,
  ArmaBranch,
  AutomationSettings,
  CdlcCatalog,
  CPUTopology,
  BulkAddResponse,
  DiskOverview,
  Downloader,
  DownloadScope,
  GameServer,
  HeadlessClientsResponse,
  LaunchArgs,
  LogContent,
  LogEntry,
  LogSearchResult,
  Mod,
  ModDetail,
  Modset,
  ModsetDiff,
  PresetImport,
  FasterImportResult,
  FasterPreview,
  MonitorSettings,
  ProblemsView,
  ProfileFileEntry,
  QueueSnapshot,
  RConStatus,
  ServerAutomation,
  ServerAutomationSettings,
  SiteSettings,
  ServerEvent,
  ServerKeysResponse,
  ServerAgentInfo,
  ConnectedPlayer,
  PlayerLogPage,
  SqfResult,
  ServerMetrics,
  ServerDiskUsage,
  ServerMod,
  ServerStatusSnapshot,
  Session,
  SignatureReport,
  Settings,
  StartupCommand,
  SteamLoginState,
} from "./types";

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

/** Set by the app so a 401 anywhere can bounce the user to the login screen. */
let unauthorizedHandler: (() => void) | null = null;
export function setUnauthorizedHandler(fn: () => void) {
  unauthorizedHandler = fn;
}

/** Send the user to the login screen, for code that finds the session gone outside request(). */
export function notifyUnauthorized() {
  unauthorizedHandler?.();
}

/**
 * The message of a failed response. Ideal answers with {"error": "..."}, but a
 * proxy in front of it, or Go's own handlers, answer with plain text, and over
 * HTTP/2 there is no status text to fall back on.
 */
async function errorMessage(res: Response): Promise<string> {
  let text = "";
  try {
    text = await res.text();
  } catch {
    /* body unreadable */
  }
  if (text) {
    try {
      const body = JSON.parse(text);
      if (typeof body?.error === "string" && body.error) return body.error;
    } catch {
      /* not JSON */
    }
    const plain = text.trim();
    if (plain && !plain.startsWith("<") && plain.length <= 300) return plain;
  }
  return res.statusText || `Request failed (HTTP ${res.status})`;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    headers: { "Content-Type": "application/json", ...(init?.headers ?? {}) },
    ...init,
  });

  if (res.status === 401) {
    unauthorizedHandler?.();
    throw new ApiError(401, "unauthorized");
  }

  if (!res.ok) {
    throw new ApiError(res.status, await errorMessage(res));
  }

  if (res.status === 204) return undefined as T;
  const text = await res.text();
  return text ? (JSON.parse(text) as T) : (undefined as T);
}

/** Which part of a log to read: from a byte offset, or the end of the file. */
export interface LogReadOptions {
  offset?: number;
  limit?: number;
  /** Read the end of the file instead of from offset. */
  tail?: boolean;
}

function logWindowQuery(window: LogReadOptions): string {
  return new URLSearchParams({
    ...(window.offset != null ? { offset: String(window.offset) } : {}),
    ...(window.limit != null ? { limit: String(window.limit) } : {}),
    ...(window.tail ? { tail: "1" } : {}),
  }).toString();
}

export const api = {
  // Auth — session check must not trigger the global 401→login redirect
  session: async () => {
    const res = await fetch("/api/session", {
      headers: { Accept: "application/json" },
    });
    if (!res.ok) {
      throw new ApiError(res.status, "failed to load session");
    }
    return (await res.json()) as Session;
  },
  login: (password: string) =>
    request<{ ok: boolean }>("/api/login", {
      method: "POST",
      body: JSON.stringify({ password }),
    }),
  logout: () => request<{ ok: boolean }>("/api/logout", { method: "POST" }),
  /** First-run setup: sets the admin password of a new install and signs in. */
  setup: (password: string) =>
    request<{ ok: boolean }>("/api/setup", {
      method: "POST",
      body: JSON.stringify({ password }),
    }),
  changePassword: (current: string, next: string) =>
    request<{ ok: boolean }>("/api/account/password", {
      method: "POST",
      body: JSON.stringify({ current, new: next }),
    }),

  // Users
  getUsers: () => request<AppUser[]>("/api/users"),
  createUser: (body: {
    steamId: string;
    isFullAdmin?: boolean;
    canManageMods?: boolean;
    canManageBranches?: boolean;
    serverIds?: number[];
  }) =>
    request<AppUser>("/api/users", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateUser: (
    id: number,
    body: {
      isFullAdmin: boolean;
      canManageMods: boolean;
      canManageBranches: boolean;
      serverIds: number[];
    },
  ) =>
    request<AppUser>(`/api/users/${id}`, {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  deleteUser: (id: number) =>
    request<{ ok: boolean }>(`/api/users/${id}`, { method: "DELETE" }),

  getCpuTopology: () => request<CPUTopology>("/api/host/cpu-topology"),

  // Settings
  getSettings: () => request<Settings>("/api/settings"),
  saveSettings: (s: {
    username: string;
    password: string;
    apiKey: string;
    downloader: Downloader;
    steamCmdPath: string;
    depotDownloaderPath: string;
    maxConcurrentDownloads: number;
    updateCheckIntervalMinutes: number;
    discordWebhookUrl: string;
    autoDownloadUpdates: boolean;
    useDocker: boolean;
  }) =>
    request<{ ok: boolean }>("/api/settings", {
      method: "POST",
      body: JSON.stringify(s),
    }),

  // Steam login (built-in gosteam downloader)
  steamStatus: () => request<SteamLoginState>("/api/steam/status"),
  steamLogin: (body: { method: "credentials" | "qr"; username?: string; password?: string }) =>
    request<{ started: boolean }>("/api/steam/login", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  steamGuard: (code: string) =>
    request<{ ok: boolean }>("/api/steam/login/guard", {
      method: "POST",
      body: JSON.stringify({ code }),
    }),
  steamLogout: () => request<{ ok: boolean }>("/api/steam/logout", { method: "POST" }),

  // Modsets
  getModsets: () => request<Modset[]>("/api/modsets"),
  /** What importing this preset would change; nothing is changed. Without a modset, a new one (or the one of the same name). */
  previewPreset: (file: File, modsetId?: number) => {
    const form = new FormData();
    form.append("modset", file);
    return request<PresetImport>(
      `/api/modsets/${modsetId ? `${modsetId}/` : ""}import?dryRun=1`,
      { method: "POST", body: form, headers: {} },
    );
  },
  /** Imports a preset as a new modset, or makes the given modset match it. */
  importPreset: (file: File, modsetId: number | undefined, download: boolean) => {
    const form = new FormData();
    form.append("modset", file);
    return request<PresetImport>(
      `/api/modsets/${modsetId ? `${modsetId}/` : ""}import${download ? "?download=1" : ""}`,
      { method: "POST", body: form, headers: {} },
    );
  },
  /** What a FASTER user.config holds and what importing it would create; nothing is changed. */
  previewFasterImport: (file: File) => {
    const form = new FormData();
    form.append("config", file);
    return request<FasterPreview>("/api/import/faster?dryRun=1", {
      method: "POST",
      body: form,
      headers: {},
    });
  },
  /** Creates a server and a modset for each chosen profile of a FASTER user.config. */
  importFaster: (
    file: File,
    options: { profiles: string[]; branchId: number; download: boolean },
  ) => {
    const form = new FormData();
    form.append("config", file);
    form.append("options", JSON.stringify(options));
    return request<FasterImportResult>("/api/import/faster", {
      method: "POST",
      body: form,
      headers: {},
    });
  },
  getExclusiveMods: (id: number) =>
    request<Mod[]>(`/api/modsets/${id}/exclusive-mods`),
  deleteModset: (id: number, deleteModIds?: number[]) =>
    request<{ ok: boolean }>(`/api/modsets/${id}`, {
      method: "DELETE",
      body: JSON.stringify({ deleteModIds: deleteModIds ?? [] }),
    }),
  updateModset: (id: number, name: string) =>
    request<{ ok: boolean }>(`/api/modsets/${id}`, {
      method: "PUT",
      body: JSON.stringify({ name }),
    }),
  removeModFromModset: (modsetId: number, modId: number) =>
    request<{ ok: boolean }>(`/api/modsets/${modsetId}/mods/${modId}`, {
      method: "DELETE",
    }),

  // Mods
  getMods: (modset?: number) =>
    request<Mod[]>(`/api/mods${modset ? `?modset=${modset}` : ""}`),
  getMod: (id: number) => request<ModDetail>(`/api/mods/${id}`),
  /** Adds every Workshop id or link found in the text. */
  bulkAddMods: (text: string, modsetId: number | null, download: boolean) =>
    request<BulkAddResponse>("/api/mods/bulk", {
      method: "POST",
      body: JSON.stringify({ text, modsetId, download }),
    }),
  deleteMod: (id: number) =>
    request<{ ok: boolean }>(`/api/mods/${id}`, { method: "DELETE" }),
  bulkDeleteMods: (ids: number[]) =>
    request<{ deleted: number; failed: number[]; reasons?: Record<string, string> }>("/api/mods/bulk-delete", {
      method: "POST",
      body: JSON.stringify({ ids }),
    }),
  checkUpdates: (modset?: number) =>
    request<Record<string, boolean>>("/api/mods/check-updates", {
      method: "POST",
      body: JSON.stringify({ modset: modset ?? null }),
    }),
  downloadMod: (id: number) =>
    request<{ status: string }>(`/api/mods/${id}/download`, { method: "POST" }),

  // Download queue
  enqueue: (scope: DownloadScope, modset?: number) =>
    request<{ enqueued: number }>("/api/downloads/enqueue", {
      method: "POST",
      body: JSON.stringify({ scope, modset: modset ?? null }),
    }),
  enqueueIds: (ids: number[]) =>
    request<{ enqueued: number }>("/api/downloads/enqueue", {
      method: "POST",
      body: JSON.stringify({ ids }),
    }),
  downloadStatus: () => request<QueueSnapshot>("/api/downloads/status"),
  /** Takes a mod out of the queue; a running download is stopped. */
  cancelDownload: (modId: number) =>
    request<{ ok: boolean }>(`/api/downloads/${modId}/cancel`, { method: "POST" }),
  /** Queues a failed mod again, or ends the wait of one due another try. */
  retryDownload: (modId: number) =>
    request<{ ok: boolean }>(`/api/downloads/${modId}/retry`, { method: "POST" }),
  /** Removes a failed mod from the queue's list. */
  dismissDownload: (modId: number) =>
    request<{ ok: boolean }>(`/api/downloads/${modId}/dismiss`, { method: "POST" }),
  cancelAllDownloads: () =>
    request<{ cancelled: number }>("/api/downloads/cancel-all", { method: "POST" }),
  retryFailedDownloads: () =>
    request<{ retried: number }>("/api/downloads/retry-failed", { method: "POST" }),
  dismissFailedDownloads: () =>
    request<{ dismissed: number }>("/api/downloads/dismiss-failed", { method: "POST" }),

  // A3Sync + startup
  generateA3Sync: () =>
    request<{ ok: boolean }>("/api/a3sync/generate", { method: "POST" }),
  startupCommand: (modset: number) =>
    request<StartupCommand>(`/api/startup-command?modset=${modset}`),

  // Branches
  getBranches: () => request<ArmaBranch[]>("/api/branches"),
  createBranch: (name: string, steamBranch: string) =>
    request<{ id: number }>("/api/branches", {
      method: "POST",
      body: JSON.stringify({ name, steamBranch }),
    }),
  deleteBranch: (id: number) =>
    request<{ ok: boolean }>(`/api/branches/${id}`, { method: "DELETE" }),
  installBranch: (id: number) =>
    request<{ ok: boolean }>(`/api/branches/${id}/install`, { method: "POST" }),
  getBranchBinaries: (id: number) =>
    request<{ binaries: string[]; preferred: string }>(`/api/branches/${id}/binaries`),

  // Servers
  getServers: () => request<GameServer[]>("/api/servers"),
  reorderServers: (ids: number[]) =>
    request<{ ok: boolean }>("/api/servers/reorder", {
      method: "PUT",
      body: JSON.stringify({ ids }),
    }),
  createServer: (body: {
    name: string;
    branchId: number;
    modsetId?: number | null;
    gamePort?: number;
    steamPort?: number;
    profileName?: string;
    serverBinary?: string;
  }) =>
    request<{ id: number; slug: string }>("/api/servers", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  getServer: (id: number) => request<GameServer>(`/api/servers/${id}`),
  updateServer: (
    id: number,
    body: {
      name: string;
      branchId: number;
      modsetId?: number | null;
      gamePort: number;
      steamPort: number;
      profileName: string;
      serverBinary: string;
      extraLaunchParams: string;
      enabledCdlcs: string[];
      cpuAffinity?: number[];
      memoryLimitMB?: number;
    },
  ) =>
    request<{ ok: boolean }>(`/api/servers/${id}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  getCdlcs: () => request<CdlcCatalog>("/api/cdlcs"),
  discoverLocalMods: (path: string) =>
    request<{ mods: { name: string; path: string }[] }>("/api/localmods/discover", {
      method: "POST",
      body: JSON.stringify({ path }),
    }),
  deleteServer: (id: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}`, { method: "DELETE" }),
  /** Full copy of a server (settings, mods, keys, configs, profiles, missions) under a new name. */
  duplicateServer: (id: number, name: string) =>
    request<{ id: number; slug: string; name: string; gamePort: number; steamPort: number }>(
      `/api/servers/${id}/duplicate`,
      { method: "POST", body: JSON.stringify({ name }) },
    ),
  provisionServer: (id: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/provision`, { method: "POST" }),
  startServer: (id: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/start`, { method: "POST" }),
  stopServer: (id: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/stop`, { method: "POST" }),
  restartServer: (id: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/restart`, { method: "POST" }),
  forceStopServer: (id: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/force-stop`, { method: "POST" }),
  getServerAutomation: (id: number) =>
    request<ServerAutomation>(`/api/servers/${id}/automation`),
  saveServerAutomation: (id: number, settings: ServerAutomationSettings) =>
    request<ServerAutomation>(`/api/servers/${id}/automation`, {
      method: "PUT",
      body: JSON.stringify(settings),
    }),
  generateRCon: (id: number) =>
    request<{ status: RConStatus; requiresRestart: boolean }>(
      `/api/servers/${id}/automation/rcon/generate`,
      { method: "POST" },
    ),
  getServerEvents: (id: number, limit: number, before?: number) =>
    request<ServerEvent[]>(
      `/api/servers/${id}/events?limit=${limit}${before ? `&before=${before}` : ""}`,
    ),
  getSiteSettings: () => request<SiteSettings>("/api/settings/site"),
  saveSiteSettings: (settings: SiteSettings) =>
    request<SiteSettings>("/api/settings/site", {
      method: "PUT",
      body: JSON.stringify(settings),
    }),
  getAppUpdate: () => request<AppUpdateStatus>("/api/app-update"),
  checkAppUpdateNow: () => request<AppUpdateStatus>("/api/app-update/check", { method: "POST" }),
  saveAppUpdateSettings: (settings: { checkEnabled: boolean }) =>
    request<AppUpdateStatus>("/api/settings/app-update", {
      method: "PUT",
      body: JSON.stringify(settings),
    }),
  // Ideal's own log
  getAppLog: (after: number) =>
    request<{ lines: AppLogLine[]; latest: number }>(`/api/app-log?after=${after}`),
  appLogDownloadUrl: "/api/app-log/download",

  // Problems inbox
  getProblems: (includeResolved = false) =>
    request<ProblemsView>(`/api/problems${includeResolved ? "?state=all" : ""}`),
  ackProblem: (id: number) =>
    request<{ ok: boolean }>(`/api/problems/${id}/ack`, { method: "POST" }),
  ackAllProblems: () => request<{ ok: boolean }>("/api/problems/ack-all", { method: "POST" }),
  dismissProblem: (id: number) =>
    request<{ ok: boolean }>(`/api/problems/${id}/dismiss`, { method: "POST" }),
  /** Free space on the data disk and what mods and branches take. */
  getDisk: () => request<DiskOverview>("/api/disk"),
  /** What a server's own folder takes on disk. */
  getServerDisk: (id: number) => request<ServerDiskUsage>(`/api/servers/${id}/disk`),
  getMonitorSettings: () => request<MonitorSettings>("/api/settings/monitor"),
  saveMonitorSettings: (settings: Partial<MonitorSettings>) =>
    request<MonitorSettings>("/api/settings/monitor", {
      method: "PUT",
      body: JSON.stringify(settings),
    }),

  getAutomationSettings: () => request<AutomationSettings>("/api/settings/automation"),
  saveAutomationSettings: (settings: AutomationSettings) =>
    request<AutomationSettings>("/api/settings/automation", {
      method: "PUT",
      body: JSON.stringify(settings),
    }),
  getServerStatus: (id: number) =>
    request<ServerStatusSnapshot>(`/api/servers/${id}/status`),
  getLaunchPreview: (id: number) =>
    request<LaunchArgs>(`/api/servers/${id}/launch`),

  // Server mods
  getServerMods: (id: number) => request<ServerMod[]>(`/api/servers/${id}/mods`),
  putServerMods: (id: number, mods: ServerMod[]) =>
    request<{ ok: boolean }>(`/api/servers/${id}/mods`, {
      method: "PUT",
      body: JSON.stringify(mods),
    }),
  /** The server add-on's switch for a server, and who is connected. */
  getServerAgent: (id: number) => request<ServerAgentInfo>(`/api/servers/${id}/agent`),
  setServerAgent: (id: number, enabled: boolean) =>
    request<{ enabled: boolean }>(`/api/servers/${id}/agent`, {
      method: "PUT",
      body: JSON.stringify({ enabled }),
    }),
  /** A server's history between two times (unix seconds). */
  getServerMetrics: (id: number, from: number, to: number) =>
    request<ServerMetrics>(`/api/servers/${id}/metrics?from=${from}&to=${to}`),
  /** Who is connected to the server right now. */
  getServerPlayers: (id: number) =>
    request<{ players: ConnectedPlayer[] }>(`/api/servers/${id}/players`),
  /** A page of the server's player log, newest first. */
  getPlayerLog: (id: number, opts: { before?: number; q?: string } = {}) => {
    const params = new URLSearchParams();
    if (opts.before) params.set("before", String(opts.before));
    if (opts.q) params.set("q", opts.q);
    const query = params.toString();
    return request<PlayerLogPage>(`/api/servers/${id}/player-log${query ? `?${query}` : ""}`);
  },
  /** Shows a message in the chat of everyone playing on the server. */
  agentSay: (id: number, message: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/agent/say`, {
      method: "POST",
      body: JSON.stringify({ message }),
    }),
  /** Removes a connected player; they can join again. */
  agentKick: (id: number, uid: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/agent/kick`, {
      method: "POST",
      body: JSON.stringify({ uid }),
    }),
  /** Puts a connected player on the game's ban list and removes them. */
  agentBan: (id: number, uid: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/agent/ban`, {
      method: "POST",
      body: JSON.stringify({ uid }),
    }),
  agentLock: (id: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/agent/lock`, { method: "POST" }),
  agentUnlock: (id: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/agent/unlock`, { method: "POST" }),
  /** Restarts the mission, goes back to a selection screen, or loads another mission. */
  agentMission: (
    id: number,
    action: "restart" | "reassign" | "select" | "change",
    mission?: string,
  ) =>
    request<{ ok: boolean }>(`/api/servers/${id}/agent/mission`, {
      method: "POST",
      body: JSON.stringify({ action, mission }),
    }),
  /** Runs SQF on the server, in the running mission. Full admins only. */
  agentSqf: (id: number, code: string) =>
    request<SqfResult>(`/api/servers/${id}/agent/sqf`, {
      method: "POST",
      body: JSON.stringify({ code }),
    }),
  /** Replaces the server's admin password with a random one and returns it, once. */
  generateAdminPassword: (id: number) =>
    request<{ password: string; restartNeeded: boolean }>(
      `/api/servers/${id}/admin-password/generate`,
      { method: "POST" },
    ),
  /** Restart in so many minutes; the players are warned on the way. */
  requestRestart: (id: number, minutes: number) =>
    request<{ adhocRestartAt: number }>(`/api/servers/${id}/restart-warned`, {
      method: "POST",
      body: JSON.stringify({ minutes }),
    }),
  /** Restart as soon as the server has been empty for a minute. */
  requestRestartWhenEmpty: (id: number) =>
    request<{ restartWhenEmpty: boolean }>(`/api/servers/${id}/restart-when-empty`, {
      method: "POST",
    }),
  /** Calls off whichever restart was asked for. */
  cancelRequestedRestart: (id: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/restart-warned`, { method: "DELETE" }),
  /** How the server's mods differ from its modset. */
  getServerModsetDiff: (id: number) =>
    request<ModsetDiff>(`/api/servers/${id}/mods/modset-diff`),
  /** Takes over the chosen part of that difference (mod ids). */
  syncServerModset: (id: number, add: number[], remove: number[]) =>
    request<{ added: number; removed: number; diff: ModsetDiff }>(
      `/api/servers/${id}/mods/sync-modset`,
      { method: "POST", body: JSON.stringify({ add, remove }) },
    ),
  /** Signature/key check per server mod entry id (against the server's key set). */
  getServerModSignatures: (id: number) =>
    request<Record<string, SignatureReport>>(`/api/servers/${id}/mods/signatures`),

  // Server keys
  getServerKeys: (id: number) => request<ServerKeysResponse>(`/api/servers/${id}/keys`),
  rescanServerKeys: (id: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/keys/rescan`, { method: "POST" }),
  uploadServerKey: (id: number, file: File) => {
    const form = new FormData();
    form.append("key", file);
    return request<{ id: number }>(`/api/servers/${id}/keys`, {
      method: "POST",
      body: form,
      headers: {},
    });
  },
  deleteServerKey: (serverId: number, keyId: number) =>
    request<{ ok: boolean }>(`/api/servers/${serverId}/keys/${keyId}`, {
      method: "DELETE",
    }),

  // Server config
  getServerConfig: (id: number, name: string) =>
    request<{ content: string }>(`/api/servers/${id}/config/${name}`),
  putServerConfig: (id: number, name: string, content: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/config/${name}`, {
      method: "PUT",
      body: JSON.stringify({ content }),
    }),

  listProfileFiles: (id: number) =>
    request<ProfileFileEntry[]>(`/api/servers/${id}/profile/files`),
  getProfileFile: (id: number, filename: string) =>
    request<{ content: string }>(
      `/api/servers/${id}/profile/${encodeURIComponent(filename)}`,
    ),
  putProfileFile: (id: number, filename: string, content: string) =>
    request<{ ok: boolean }>(
      `/api/servers/${id}/profile/${encodeURIComponent(filename)}`,
      { method: "PUT", body: JSON.stringify({ content }) },
    ),

  // Logs
  listServerLogs: (id: number) => request<LogEntry[]>(`/api/servers/${id}/logs`),
  getServerLog: (id: number, filename: string, window: LogReadOptions = {}) =>
    request<LogContent>(
      `/api/servers/${id}/logs/${encodeURIComponent(filename)}?${logWindowQuery(window)}`,
    ),
  /** Searches every line of the file, ignoring case. */
  searchServerLog: (id: number, filename: string, query: string) =>
    request<LogSearchResult>(
      `/api/servers/${id}/logs/${encodeURIComponent(filename)}/search?${new URLSearchParams({ q: query })}`,
    ),
  deleteServerLog: (id: number, filename: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/logs/${encodeURIComponent(filename)}`, {
      method: "DELETE",
    }),
  deleteServerLogs: (id: number, names: string[]) =>
    request<{ deleted: string[]; failed: { name: string; error: string }[] }>(
      `/api/servers/${id}/logs/delete`,
      {
        method: "POST",
        body: JSON.stringify({ names }),
      },
    ),
  downloadServerLog: async (id: number, filename: string) => {
    const res = await fetch(`/api/servers/${id}/logs/${encodeURIComponent(filename)}/download`);
    if (res.status === 401) {
      unauthorizedHandler?.();
      throw new ApiError(401, "unauthorized");
    }
    if (!res.ok) {
      throw new ApiError(res.status, await errorMessage(res));
    }
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  },

  // Headless clients
  getHeadless: (id: number) =>
    request<HeadlessClientsResponse>(`/api/servers/${id}/headless`),
  setHeadlessCount: (id: number, count: number) =>
    request<HeadlessClientsResponse>(`/api/servers/${id}/headless`, {
      method: "PUT",
      body: JSON.stringify({ count }),
    }),
  startHeadless: (id: number, slot: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/headless/${slot}/start`, {
      method: "POST",
    }),
  stopHeadless: (id: number, slot: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/headless/${slot}/stop`, {
      method: "POST",
    }),
  restartHeadless: (id: number, slot: number) =>
    request<{ ok: boolean }>(`/api/servers/${id}/headless/${slot}/restart`, {
      method: "POST",
    }),
  listHeadlessLogs: (id: number, slot: number) =>
    request<LogEntry[]>(`/api/servers/${id}/headless/${slot}/logs`),
  getHeadlessLog: (id: number, slot: number, filename: string, window: LogReadOptions = {}) =>
    request<LogContent>(
      `/api/servers/${id}/headless/${slot}/logs/${encodeURIComponent(filename)}?${logWindowQuery(window)}`,
    ),
  searchHeadlessLog: (id: number, slot: number, filename: string, query: string) =>
    request<LogSearchResult>(
      `/api/servers/${id}/headless/${slot}/logs/${encodeURIComponent(filename)}/search?${new URLSearchParams({ q: query })}`,
    ),
  deleteHeadlessLog: (id: number, slot: number, filename: string) =>
    request<{ ok: boolean }>(
      `/api/servers/${id}/headless/${slot}/logs/${encodeURIComponent(filename)}`,
      { method: "DELETE" },
    ),
  downloadHeadlessLog: async (id: number, slot: number, filename: string) => {
    const res = await fetch(
      `/api/servers/${id}/headless/${slot}/logs/${encodeURIComponent(filename)}/download`,
    );
    if (res.status === 401) {
      unauthorizedHandler?.();
      throw new ApiError(401, "unauthorized");
    }
    if (!res.ok) {
      throw new ApiError(res.status, await errorMessage(res));
    }
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  },

  // Missions
  listMissions: (id: number) => request<LogEntry[]>(`/api/servers/${id}/missions`),
  setMissionHttpServe: (id: number, enabled: boolean) =>
    request<{ ok: boolean; missionHttpServe: boolean; missionHttpPath: string }>(
      `/api/servers/${id}/missions/http-serve`,
      {
        method: "PUT",
        body: JSON.stringify({ enabled }),
      },
    ),
  uploadMission: (id: number, file: File) => {
    const form = new FormData();
    form.append("mission", file);
    return request<{ name: string }>(`/api/servers/${id}/missions/upload`, {
      method: "POST",
      body: form,
      headers: {},
    });
  },
  deleteMission: (id: number, name: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/missions/${encodeURIComponent(name)}`, {
      method: "DELETE",
    }),
  deleteMissions: (id: number, names: string[]) =>
    request<{ deleted: string[]; failed: { name: string; error: string }[] }>(
      `/api/servers/${id}/missions/delete`,
      {
        method: "POST",
        body: JSON.stringify({ names }),
      },
    ),
  downloadMission: async (id: number, name: string) => {
    const res = await fetch(
      `/api/servers/${id}/missions/${encodeURIComponent(name)}/download`,
    );
    if (res.status === 401) {
      unauthorizedHandler?.();
      throw new ApiError(401, "unauthorized");
    }
    if (!res.ok) {
      throw new ApiError(res.status, await errorMessage(res));
    }
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = name;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  },
};
