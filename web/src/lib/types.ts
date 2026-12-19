export interface Mod {
  id: number;
  workshopId: string;
  name: string;
  downloaded: boolean;
  localPath: string;
  lastUpdated: string;
  lastChecked: string;
  updateAvailable: boolean;
  /** Last .pbo/.bisign/.bikey check of the current download; absent = not checked yet. */
  signature?: SignatureReport;
  /** What the downloaded mod takes on disk; 0 when not downloaded or not measured yet. */
  sizeBytes: number;
}

export type SignatureStatus = "ok" | "missing_key" | "unsigned" | "no_pbos" | "unknown";

export interface SignatureReport {
  status: SignatureStatus;
  pboCount: number;
  signedCount: number;
  unsignedPbos?: string[];
  unmatchedPbos?: string[];
  unmatchedCount?: number;
  authorities?: string[];
  keys?: string[];
  missingKeys?: string[];
}

export interface Modset {
  id: number;
  name: string;
  createdAt: string;
}

export type Downloader = "gosteam" | "depotdownloader" | "steamcmd";

export interface Settings {
  username: string;
  apiKey: string;
  hasPassword: boolean;
  downloader: Downloader;
  steamCmdPath: string;
  depotDownloaderPath: string;
  maxConcurrentDownloads: number;
  updateCheckIntervalMinutes: number;
  discordWebhookUrl: string;
  autoDownloadUpdates: boolean;
  useDocker: boolean;
  platform: string;
  dockerAvailable: boolean;
}

export type SteamLoginPhase =
  | "idle"
  | "connecting"
  | "guard_required"
  | "qr_challenge"
  | "logged_in"
  | "error";

export interface SteamLoginState {
  phase: SteamLoginPhase;
  username?: string;
  guardKind?: "email" | "device" | "unknown";
  challengeUrl?: string;
  error?: string;
  /** What is going on while connecting, when there is more to say. */
  message?: string;
}

/**
 * "retrying": a try failed and the next one is scheduled. "error": failed for
 * good; it stays in the list until it is retried or dismissed.
 */
export type DownloadStatus = "queued" | "downloading" | "retrying" | "done" | "error";

export interface QueueItem {
  id: number;
  workshopId: string;
  name: string;
  status: DownloadStatus;
  percentage: number;
  message: string;
  fileName: string;
  /** Tries that failed so far. */
  attempts: number;
  /** When a retrying item is tried again (ISO time). */
  nextAttemptAt?: string;
}

export interface QueueSnapshot {
  /** Anything queued, downloading or due a retry. */
  processing: boolean;
  active: number;
  total: number;
  /** Items that have ended, well or badly. */
  done: number;
  /** Items that failed for good. */
  failed: number;
  /** Why nothing is being started; empty while the queue runs. */
  paused: string;
  items: QueueItem[];
}

export interface StartupCommand {
  command: string;
  keysPath: string;
  modPaths: string[];
}

export type DownloadScope = "all" | "outdated" | "missing";

export interface ModsetDiffEntry {
  modId: number;
  workshopId: string;
  name: string;
  downloaded: boolean;
}

/** How a server's mod list differs from its modset. */
export interface ModsetDiff {
  /** 0 when the server has no modset. */
  modsetId: number;
  modsetName: string;
  /** In the modset, not on the server. */
  add: ModsetDiffEntry[];
  /** On the server from the modset, no longer in it. */
  remove: ModsetDiffEntry[];
  /** On the server, added by hand, not in the modset. */
  extra: ModsetDiffEntry[];
  unchanged: number;
}

/** What adding one Workshop item did. */
export type BulkAddStatus = "added" | "existing" | "not_found" | "wrong_game";

export interface BulkAddResult {
  workshopId: string;
  name?: string;
  modId?: number;
  status: BulkAddStatus;
  /** Newly put into the chosen modset. */
  linked?: boolean;
}

export interface BulkAddResponse {
  results: BulkAddResult[];
  /** Pasted entries that are neither an id nor a Workshop link (the first few). */
  rejected: string[];
  rejectedCount: number;
  added: number;
  existing: number;
  linked: number;
  failed: number;
  enqueued: number;
}

export interface PresetMod {
  id?: number;
  workshopId: string;
  name: string;
  /** In the catalogue already. */
  known: boolean;
  downloaded: boolean;
}

/** What importing a launcher preset does, or did, to a modset. */
export interface PresetImport {
  /** The preset's own name (or its file name). */
  name: string;
  /** The modset that is changed; 0 before a new one is created. */
  modsetId: number;
  modsetName: string;
  add: PresetMod[];
  remove: PresetMod[];
  unchanged: number;
  /** Workshop mods the preset lists. */
  total: number;
  /** Local mods in the preset, which cannot be imported. */
  skippedLocal: number;
  /** The preset's mods that are not downloaded yet. */
  toDownload: number;
  applied: boolean;
  enqueued: number;
}

/** One FASTER server profile, as the import preview shows it. */
export interface FasterProfile {
  /** Names the profile within its file. */
  id: string;
  name: string;
  hostname: string;
  port: number;
  maxPlayers: number;
  headless: number;
  /** Mods for everyone, for the server only, and ones that only lend their key. */
  mods: { client: number; server: number; optional: number };
  cdlcs: string[];
  launchParams: string;
  /** Missions in the profile's rotation; their files are not in FASTER's settings. */
  missions: string[];
  /** A server of this name is in Ideal already. */
  exists: boolean;
  /** The profile's Workshop mods Ideal has no files of yet. */
  toDownload: { workshopId: string; sizeBytes: number }[];
  notes: string[];
}

/** What a FASTER user.config holds and what importing it would create. */
export interface FasterPreview {
  profiles: FasterProfile[];
  branches: { id: number; name: string; installed: boolean }[];
  defaultBranchId: number;
  /** FASTER's Steam Web API key: taken ("set"), Ideal keeps its own ("kept"), or FASTER has none. */
  apiKey: "set" | "kept" | "none";
  notes: string[];
}

export interface FasterServerResult {
  profileId: string;
  name: string;
  /** 0 when the profile could not be imported; error says why. */
  serverId: number;
  slug?: string;
  modsetId?: number;
  modsetName?: string;
  mods: number;
  error?: string;
  notes: string[];
}

export interface FasterImportResult {
  servers: FasterServerResult[];
  created: number;
  failed: number;
  enqueued: number;
  apiKeySet: boolean;
}

export interface SessionUser {
  id: number;
  steamId: string;
  displayName: string;
  avatarUrl: string;
}

export interface SessionPermissions {
  isFullAdmin: boolean;
  canManageMods: boolean;
  canManageBranches: boolean;
  serverIds: number[];
  canAccessServers: boolean;
  hasAnyAccess: boolean;
}

export interface Session {
  authenticated: boolean;
  /** False until a full admin has set the site address in Settings. */
  steamLoginEnabled?: boolean;
  /** True on a new install, until its admin password has been set on the setup page. */
  setupRequired?: boolean;
  subjectType?: "password_admin" | "user";
  user?: SessionUser;
  permissions?: SessionPermissions;
  /** The running Ideal version, e.g. "v1.0.7" or "dev". Only sent when signed in. */
  version?: string;
}

/** Ideal's own version and the latest release found on GitHub. */
export interface AppUpdateStatus {
  currentVersion: string;
  /** False for builds not made from a release tag; those never check. */
  isRelease: boolean;
  checkEnabled: boolean;
  /** Empty until a check has found a release. */
  latestVersion: string;
  updateAvailable: boolean;
  releaseUrl: string;
  checkedAt: string | null;
  /** Why the last check failed; empty when it worked. */
  error: string;
}

/** The addresses this installation is reached under; Steam sign-in works only at these. */
export interface SiteSettings {
  siteUrls: string[];
}

export interface AppUser {
  id: number;
  steamId: string;
  displayName: string;
  avatarUrl: string;
  isFullAdmin: boolean;
  canManageMods: boolean;
  canManageBranches: boolean;
  serverIds: number[];
  createdAt: string;
  lastLoginAt?: string | null;
}

export interface ArmaBranch {
  id: number;
  name: string;
  steamBranch: string;
  installPath: string;
  installed: boolean;
  lastUpdated: string;
  buildId: string;
  updateAvailable: boolean;
  lastChecked: string;
  /** What the installed branch takes on disk; 0 when not installed or not measured yet. */
  sizeBytes: number;
}

export interface BranchInstallSnapshot {
  branchId: number;
  installing: boolean;
  message: string;
  percentage: number;
  error?: string;
}

export type ServerStatus = "stopped" | "starting" | "running" | "stopping" | "unknown";

export interface ModServerRef {
  id: number;
  name: string;
  slug: string;
  status: ServerStatus;
}

export interface ModDetail extends Mod {
  modsets: Modset[];
  servers: ModServerRef[];
}

export interface GameServer {
  id: number;
  name: string;
  slug: string;
  branchId: number;
  modsetId?: number;
  gamePort: number;
  steamPort: number;
  profileName: string;
  serverBinary: string;
  extraLaunchParams: string;
  enabledCdlcs: string[];
  headlessCount: number;
  missionHttpServe: boolean;
  missionHttpPath: string;
  sortOrder: number;
  /** Logical CPU indices (complete HT pairs). Empty = no pinning. */
  cpuAffinity: number[];
  /** Shared RAM cap for dedicated + headless (MB). 0 = unlimited. */
  memoryLimitMB: number;
  status: ServerStatus;
  pid: number;
  activeRpt: string;
  createdAt: string;
  updatedAt: string;
}

export interface CPUTopology {
  logicalCount: number;
  pairs: number[][];
}

export interface CdlcInfo {
  code: string;
  name: string;
  available: boolean;
}

export interface CdlcCatalog {
  installed: boolean;
  items: CdlcInfo[];
}

export interface ServerMod {
  id?: number;
  serverId?: number;
  modId?: number;
  customPath?: string;
  label: string;
  isServerMod: boolean;
  /** Key-only: the mod's .bikey is added to the server but the mod is never loaded. */
  optional?: boolean;
  enabled?: boolean;
  source?: string;
  sortOrder?: number;
  /** Why a custom path is not being used (read-only, set by the server). */
  pathError?: string;
}

export interface ServerKey {
  id: number;
  serverId: number;
  filename: string;
  sourcePath: string;
}

export interface ServerKeysResponse {
  base: string[];
  custom: ServerKey[];
  auto: string[];
}

export interface HeadlessClientSnapshot {
  serverId: number;
  slot: number;
  profileName: string;
  status: ServerStatus;
  pid: number;
  activeRpt: string;
  uptime: number;
  startedAt?: string;
  metrics?: ProcessMetrics;
}

export interface HeadlessClientsResponse {
  count: number;
  clients: HeadlessClientSnapshot[];
}

export interface ProcessMetrics {
  /** Process CPU usage over the last sample interval; may exceed 100% on multi-core. */
  cpuPercent: number;
  /** Logical CPU count (for gauge scale: full = 100% × cpuCount). */
  cpuCount: number;
  /** Overall host CPU utilization 0–100 (all cores averaged). */
  hostCpuPercent: number;
  memoryBytes: number;
  /** Host memory currently in use (all processes). */
  memoryUsedBytes: number;
  /** Host physical/virtual memory total for RAM gauge. */
  memoryTotalBytes: number;
  threads: number;
  /** Host aggregate NIC receive throughput (bytes/sec). */
  netRecvBytesPerSec: number;
  /** Host aggregate NIC transmit throughput (bytes/sec). */
  netSentBytesPerSec: number;
}

export interface ServerStatusSnapshot {
  id: number;
  name: string;
  slug: string;
  status: ServerStatus;
  pid: number;
  activeRpt: string;
  uptime: number;
  startedAt?: string;
  metrics?: ProcessMetrics;
  headless?: HeadlessClientSnapshot[];
  /** Lifecycle operation in progress. */
  op?: string;
  autostart?: boolean;
  /** Unix seconds of the next automatic restart attempt. */
  retryAt?: number;
  /** Recent failed runs counted towards giving up. */
  failures?: number;
  gaveUp?: boolean;
  /** Stopped on purpose, so it stays off when Ideal launches. */
  userStopped?: boolean;
  /** Unix seconds of the next planned restart. */
  nextRestartAt?: number;
  /** All automation is paused globally. */
  paused?: boolean;
  /** Unix seconds of a restart someone asked for. */
  adhocRestartAt?: number;
  /** A restart is waiting for the server to be empty. */
  restartWhenEmpty?: boolean;
  /** The server runs content a start would no longer load; drift says what changed. */
  restartNeeded?: boolean;
  drift?: DriftItem[];
  /** Connected players, when something can tell. Absent means unknown, not zero. */
  players?: number;
  /** What the server add-on reports, while the server runs. */
  agent?: AgentStatus;
}

/** The server add-on's state for a running server, and what it reports. */
export interface AgentStatus {
  /**
   * off: switched off for this server. unavailable: this build or this server
   * binary cannot have it. waiting: not reported in (yet). connected: reported
   * in, no mission. playing: a mission runs. frozen: its game loop went quiet.
   */
  state: "off" | "unavailable" | "waiting" | "connected" | "playing" | "frozen";
  reason?: string;
  mission?: string;
  world?: string;
  /** Unix seconds. */
  missionSince?: number;
  players: number;
  headless: number;
  units: number;
  fps: number;
  fpsMin: number;
  /** Unix seconds of the game loop's last sign of life. */
  lastTick?: number;
}

export interface AgentPlayer {
  uid: string;
  name: string;
  headless: boolean;
  /** 0 no, 1 voted in, 2 logged in. */
  admin: number;
}

/** Someone connected right now, with when they joined (unix seconds), if Ideal saw it. */
export interface ConnectedPlayer extends AgentPlayer {
  since?: number;
}

/** One stay of one player on a server, from the player log. */
export interface PlayerSession {
  id: number;
  uid: string;
  name: string;
  /** Unix seconds; leftAt is 0 while they are connected. */
  joinedAt: number;
  leftAt: number;
  /** The mission that ran when they joined. */
  mission: string;
  /** left, kicked, banned, server_stopped or unseen; empty while connected. */
  reason: string;
}

/** One point of a server's history: a measurement, or the average of five minutes. */
export interface MetricsPoint {
  /** Unix seconds. */
  t: number;
  /** Percent of one core. */
  cpu: number;
  /** Bytes. */
  mem: number;
  /** The highest values within an average; absent for a single measurement. */
  cpuMax?: number;
  memMax?: number;
  /** Null when the server add-on did not report it, which is not zero. */
  fps: number | null;
  fpsMin: number | null;
  players: number | null;
}

/** Something that happened to the server within the time a chart shows. */
export interface MetricsEvent {
  t: number;
  kind: string;
  detail?: string;
}

export interface ServerMetrics {
  from: number;
  to: number;
  /** Seconds between points: 15 for single measurements, 300 for averages. */
  resolution: number;
  points: MetricsPoint[];
  events: MetricsEvent[];
}

/** What code run from the console came to. */
export interface SqfResult {
  /** The returned value, as the game writes it. */
  text: string;
  /** The text is only the beginning of the value. */
  cut: boolean;
  /** The code returned no value (a script error ends the same way). */
  nothing: boolean;
}

export interface PlayerLogPage {
  sessions: PlayerSession[];
  more: boolean;
  /** Days an entry is kept after the player left. */
  keptDays: number;
}

export interface ServerAgentInfo {
  /** The server's own switch; takes effect at its next start. */
  enabled: boolean;
  /** Whether this build of Ideal carries the add-on, and why not. */
  available: boolean;
  reason?: string;
  players: AgentPlayer[];
}

/** One way a running server's content differs from what a start would load now. */
export interface DriftItem {
  kind: "branch_updated" | "branch_changed" | "mod_updated" | "mod_added" | "mod_removed";
  id: number;
  name: string;
}

export interface RestartSlot {
  /** Minute of the day, UTC. */
  m: number;
  /** Weekday mask in UTC, bit 0 = Sunday. */
  d: number;
}

export interface RConStatus {
  configured: boolean;
  port: number;
  source: string;
  battleyeEnabled: boolean;
  restrictRcon: string;
}

export interface ServerAutomationSettings {
  autostart: boolean;
  restartOnCrash: boolean;
  scheduleEnabled: boolean;
  warnMinutes: number[];
  restartSlots: RestartSlot[];
}

export interface ServerAutomation extends ServerAutomationSettings {
  serverId: number;
  userStopped: boolean;
  /** Unix seconds, 0 if Ideal hasn't given up on it. */
  gaveUpAt: number;
  failures: number;
  rcon: RConStatus;
}

export interface AutomationSettings {
  paused: boolean;
  bootDelaySec: number;
  bootGapSec: number;
  warningTemplate: string;
}

export interface ServerEvent {
  id: number;
  serverId: number;
  at: string;
  kind: string;
  actor: string;
  detail: string;
  /** Kind-specific detail as JSON text; an "exited" entry carries an ExitSummary. */
  data?: string;
}

/** How a server process ended when nobody asked it to. */
export interface ExitSummary {
  /** Missing when Ideal could not read it. */
  exitCode?: number;
  /** The signal that killed it, e.g. "SIGSEGV". Linux only. */
  signal?: string;
  /** In words, e.g. "exit code 0xC0000005 (access violation)". */
  reason: string;
  uptimeSec: number;
  /** The log the last lines were read from. */
  logFile?: string;
  logTail?: string[];
  /** Names of crash dump files written during that run. */
  dumps?: string[];
}

export type ProblemKind =
  | "download_failed"
  | "branch_install_failed"
  | "start_failed"
  | "crash"
  | "gave_up"
  | "steam_login"
  | "low_disk"
  | "no_space"
  | "server_frozen"
  | "agent_missing"
  | "weak_admin_password";

/** What a problem is about; it decides where the problem links to and who sees it. */
export type ProblemSubject = "server" | "mod" | "branch" | "steam" | "host" | "downloads" | "";

/** One entry in the problems inbox. Times are unix seconds; 0 means "not yet". */
export interface Problem {
  id: number;
  kind: ProblemKind | string;
  severity: "error" | "warning";
  subjectType: ProblemSubject;
  subjectId: number;
  subjectName: string;
  title: string;
  detail: string;
  /** Kind-specific extra detail, as JSON text. */
  data?: string;
  firstAt: number;
  lastAt: number;
  /** How many times it has happened since it was opened. */
  count: number;
  ackedAt: number;
  ackedBy: string;
  resolvedAt: number;
  /** A person's name when dismissed by hand, "system" when it went away by itself. */
  resolvedBy: string;
}

export interface ProblemsView {
  problems: Problem[];
  /** Unresolved problems. */
  open: number;
  /** Unresolved problems nobody has acknowledged yet. */
  unseen: number;
}

export interface MonitorSettings {
  /** Warn when the data disk has less free space than this many GB. 0 = off. */
  lowDiskWarnGb: number;
  /** Downloads and installs leave this many GB of the data disk free. 0 = off. */
  diskReserveGb: number;
  /** Seconds a server in a mission may go without a game tick before it counts as frozen. */
  frozenAfterSec: number;
  /** Days the servers' player logs are kept. */
  playerLogDays: number;
  /** Days the servers' history of CPU, memory, frame rate and players is kept. */
  metricsRetentionDays: number;
}

/** The disk that holds Ideal's data, and what the downloaded content takes of it. */
export interface DiskOverview {
  freeBytes: number;
  totalBytes: number;
  /** What downloads and installs leave free. */
  reserveBytes: number;
  /** The level under which the low-disk warning is raised. */
  warnBytes: number;
  modsBytes: number;
  modsCount: number;
  branchesBytes: number;
  branchesCount: number;
  /** Downloaded mods and installed branches whose size is not known yet. */
  unmeasured: number;
}

/** What a server's own folder takes, by its top-level entries, largest first. */
export interface ServerDiskUsage {
  totalBytes: number;
  entries: { name: string; bytes: number; isDir: boolean }[];
}

export interface AllServersSnapshot {
  servers: ServerStatusSnapshot[];
}

export interface LaunchArgs {
  command: string;
  modParam: string;
  serverModParam: string;
  binary: string;
  args: string[];
  workingDir: string;
}

export interface LogEntry {
  name: string;
  path: string;
  size: number;
  modTime: string;
}

export interface ProfileFileEntry {
  name: string;
  size: number;
  modTime: string;
}

/** A part of a log file, cut on line boundaries. Offsets are in bytes. */
export interface LogContent {
  content: string;
  totalSize: number;
  /** Where the content starts in the file. */
  offset: number;
  /** Where it ends, which is where the next part continues. */
  nextOffset?: number;
  truncated?: boolean;
}

/** One line found by searching a whole log file. */
export interface LogMatch {
  /** 1-based line number in the file. */
  line: number;
  /** Byte offset of the start of the line. */
  offset: number;
  text: string;
}

export interface LogSearchResult {
  matches: LogMatch[];
  /** Every matching line; `matches` holds only the first ones. */
  total: number;
  truncated: boolean;
  lines: number;
  size: number;
}

/** One line of Ideal's own log; `seq` lets a page ask for what came after. */
export interface AppLogLine {
  seq: number;
  text: string;
}
