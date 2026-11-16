import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Loader2, OctagonAlert, Play, Snowflake, Square } from "lucide-react";
import {
  CartesianGrid,
  Line,
  LineChart,
  ReferenceLine,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { api } from "@/lib/api";
import type { MetricsEvent, MetricsPoint } from "@/lib/types";
import { formatBytes, formatCpuPercent } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { QueryError } from "@/components/QueryError";

/*
 * Colours of the marks. Two series colours, checked together against this
 * app's dark surface for contrast and for the common colour-vision
 * deficiencies; text never wears them. The grid and axes sit one step off the
 * surface. "Critical" is the status colour and marks nothing but a crash.
 */
const SERIES_1 = "#3987e5";
const SERIES_2 = "#d95926";
const GRID = "#2c2c2a";
const AXIS = "#383835";
const MARK = "#6f6e69";
const CRITICAL = "#d03b3b";

const GIB = 1024 * 1024 * 1024;

const RANGES = [
  { id: "1h", label: "1 hour", seconds: 3600 },
  { id: "6h", label: "6 hours", seconds: 6 * 3600 },
  { id: "24h", label: "24 hours", seconds: 24 * 3600 },
  { id: "7d", label: "7 days", seconds: 7 * 86400 },
  { id: "30d", label: "30 days", seconds: 30 * 86400 },
] as const;
type RangeId = (typeof RANGES)[number]["id"];

/** What a chart draws: one row per point in time; null where nothing was measured. */
interface Row {
  t: number;
  cpu: number | null;
  cpuMax: number | null;
  mem: number | null;
  memMax: number | null;
  fps: number | null;
  fpsMin: number | null;
  players: number | null;
}

const EMPTY: Omit<Row, "t"> = {
  cpu: null,
  cpuMax: null,
  mem: null,
  memMax: null,
  fps: null,
  fpsMin: null,
  players: null,
};

/**
 * Turns the points into rows, with an empty row wherever the server was not
 * measured for a while, so that a line stops there instead of bridging the
 * time the server was down.
 */
function toRows(points: MetricsPoint[], resolution: number): Row[] {
  const rows: Row[] = [];
  let last = 0;
  for (const p of points) {
    if (last && p.t - last > resolution * 2.5) {
      rows.push({ t: last + resolution, ...EMPTY });
    }
    rows.push({
      t: p.t,
      cpu: p.cpu,
      cpuMax: p.cpuMax ?? null,
      mem: p.mem,
      memMax: p.memMax ?? null,
      fps: p.fps,
      fpsMin: p.fpsMin,
      players: p.players,
    });
    last = p.t;
  }
  return rows;
}

function clock(t: number, withDate: boolean): string {
  const d = new Date(t * 1000);
  const time = d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  if (!withDate) return time;
  return `${d.toLocaleDateString(undefined, { day: "numeric", month: "short" })} ${time}`;
}

/** Round steps for a value axis: 1, 2, 2.5 or 5 times a power of ten. */
function niceStep(rough: number): number {
  const power = Math.pow(10, Math.floor(Math.log10(Math.max(rough, 1e-9))));
  const unit = rough / power;
  return (unit <= 1 ? 1 : unit <= 2 ? 2 : unit <= 2.5 ? 2.5 : unit <= 5 ? 5 : 10) * power;
}

/**
 * The marks of a value axis: from zero up to a round number at or above the
 * highest value, in round steps. unit is what the numbers are counted in on
 * the axis (a gigabyte for memory), so that the marks are round in that unit.
 */
function valueTicks(max: number, atLeast: number, unit: number, whole: boolean): number[] {
  const top = Math.max(max, atLeast) / unit;
  let step = niceStep(top / 4);
  if (whole) step = Math.max(1, Math.round(step));
  const ticks: number[] = [];
  for (let v = 0; v < top + step - 1e-9; v += step) ticks.push(v * unit);
  return ticks;
}

const TIME_STEPS = [300, 600, 900, 1800, 3600, 7200, 10800, 21600, 43200, 86400, 2 * 86400, 7 * 86400];

/** The marks of the time axis: on round local times, at most eight of them. */
function timeTicks(from: number, to: number): number[] {
  const step = TIME_STEPS.find((s) => (to - from) / s <= 8) ?? TIME_STEPS[TIME_STEPS.length - 1];
  // Local midnight is not a multiple of a day in unix time; shift by the
  // offset so that a step of a day or of six hours lands on local hours.
  const offset = new Date(to * 1000).getTimezoneOffset() * 60;
  const ticks: number[] = [];
  for (let t = Math.ceil((from - offset) / step) * step + offset; t <= to; t += step) ticks.push(t);
  return ticks;
}

function fullTime(t: number): string {
  return new Date(t * 1000).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "medium" });
}

/** What happened to the server at a mark, in a word, and how the mark looks. */
const EVENT: Record<string, { label: string; crash?: boolean; icon: typeof Play }> = {
  started: { label: "started", icon: Play },
  boot_start: { label: "started", icon: Play },
  restarted: { label: "restarted", icon: Play },
  planned_restart: { label: "planned restart", icon: Play },
  stopped: { label: "stopped", icon: Square },
  exited: { label: "exited unexpectedly", crash: true, icon: OctagonAlert },
  start_failed: { label: "failed to start", crash: true, icon: OctagonAlert },
  frozen: { label: "looked frozen", icon: Snowflake },
};

interface SeriesDef {
  key: keyof Omit<Row, "t">;
  label: string;
  color: string;
  /** Another value of the same point to show beside it in the readout. */
  also?: { key: keyof Omit<Row, "t">; label: string };
}

interface ChartProps {
  title: string;
  hint: string;
  rows: Row[];
  from: number;
  to: number;
  events: MetricsEvent[];
  series: SeriesDef[];
  format: (v: number) => string;
  /** Players come and go in whole steps. */
  step?: boolean;
  /** The lowest top of the value axis, so that a quiet chart is not all noise. */
  atLeast: number;
  /** What the value axis counts in, when not in ones: a gigabyte for memory. */
  unit?: number;
  /** The value axis has whole steps only: there is no half player. */
  whole?: boolean;
  /** How the value axis writes its marks, when not as the readout does. */
  formatTick?: (v: number) => string;
  /** Shown instead of the plot when no row has a value for this chart. */
  whenEmpty: string;
}

function Readout({
  active,
  label,
  payload,
  series,
  format,
}: {
  active?: boolean;
  label?: number;
  payload?: { payload?: Row }[];
  series: SeriesDef[];
  format: (v: number) => string;
}) {
  const row = payload?.[0]?.payload;
  if (!active || !row || label == null) return null;
  const shown = series.filter((s) => row[s.key] != null);
  if (shown.length === 0) return null;
  return (
    <div className="rounded-md border border-border bg-popover px-3 py-2 text-xs shadow-md">
      <p className="mb-1 text-muted-foreground">{fullTime(label)}</p>
      {shown.map((s) => {
        const also = s.also ? row[s.also.key] : null;
        return (
          <p key={s.key} className="flex items-center gap-2">
            <span className="inline-block h-0.5 w-3 rounded" style={{ background: s.color }} />
            <span className="font-semibold tabular-nums text-foreground">{format(row[s.key] as number)}</span>
            <span className="text-muted-foreground">
              {s.label}
              {also != null && `, ${s.also!.label} ${format(also)}`}
            </span>
          </p>
        );
      })}
    </div>
  );
}

function Chart({
  title,
  hint,
  rows,
  from,
  to,
  events,
  series,
  format,
  step,
  atLeast,
  unit = 1,
  whole = false,
  formatTick,
  whenEmpty,
}: ChartProps) {
  const hasData = rows.some((r) => series.some((s) => r[s.key] != null));
  const withDate = to - from > 86400;
  let highest = 0;
  for (const r of rows) for (const s of series) highest = Math.max(highest, r[s.key] ?? 0);
  const yTicks = valueTicks(highest, atLeast, unit, whole);
  const xTicks = timeTicks(from, to);
  // The value at the end of each line is written beside it, so that two lines
  // are told apart by more than their colour.
  const lastWith = (key: SeriesDef["key"]) => {
    for (let i = rows.length - 1; i >= 0; i--) if (rows[i][key] != null) return i;
    return -1;
  };

  return (
    <div className="flex flex-col gap-1">
      <div className="flex flex-wrap items-baseline gap-x-3">
        <h3 className="text-sm font-medium">{title}</h3>
        <span className="text-xs text-muted-foreground">{hint}</span>
        {series.length > 1 && (
          <span className="ml-auto flex gap-3 text-xs text-muted-foreground">
            {series.map((s) => (
              <span key={s.key} className="flex items-center gap-1.5">
                <span className="inline-block h-0.5 w-4 rounded" style={{ background: s.color }} />
                {s.label}
              </span>
            ))}
          </span>
        )}
      </div>
      {!hasData ? (
        <p className="flex h-24 items-center text-xs text-muted-foreground">{whenEmpty}</p>
      ) : (
        <div className="h-44">
          <ResponsiveContainer width="100%" height="100%">
            <LineChart data={rows} syncId="server-history" margin={{ top: 14, right: 56, bottom: 0, left: 0 }}>
              <CartesianGrid vertical={false} stroke={GRID} />
              <XAxis
                dataKey="t"
                type="number"
                scale="time"
                domain={[from, to]}
                ticks={xTicks}
                tickFormatter={(t: number) => clock(t, withDate)}
                tick={{ fontSize: 11, fill: "currentColor" }}
                className="text-muted-foreground"
                stroke={AXIS}
                tickLine={false}
                interval="preserveStartEnd"
                minTickGap={24}
              />
              <YAxis
                width={64}
                domain={[0, yTicks[yTicks.length - 1]]}
                ticks={yTicks}
                tickFormatter={formatTick ?? format}
                tick={{ fontSize: 11, fill: "currentColor" }}
                className="text-muted-foreground"
                stroke={AXIS}
                tickLine={false}
                axisLine={false}
              />
              {events.map((e, i) => {
                const kind = EVENT[e.kind];
                if (!kind) return null;
                return (
                  <ReferenceLine
                    key={`${e.t}-${i}`}
                    x={e.t}
                    stroke={kind.crash ? CRITICAL : MARK}
                    strokeWidth={1}
                    ifOverflow="hidden"
                  />
                );
              })}
              <Tooltip
                cursor={{ stroke: MARK, strokeWidth: 1 }}
                isAnimationActive={false}
                content={<Readout series={series} format={format} />}
              />
              {series.map((s) => {
                const end = lastWith(s.key);
                return (
                  <Line
                    key={s.key}
                    dataKey={s.key}
                    name={s.label}
                    type={step ? "stepAfter" : "linear"}
                    stroke={s.color}
                    strokeWidth={2}
                    strokeLinejoin="round"
                    strokeLinecap="round"
                    dot={false}
                    activeDot={{ r: 4, stroke: "var(--card)", strokeWidth: 2 }}
                    connectNulls={false}
                    isAnimationActive={false}
                    label={(p: { x?: number; y?: number; index?: number; value?: number }) =>
                      p.index === end && p.value != null && p.x != null && p.y != null ? (
                        <text
                          x={p.x + 6}
                          y={p.y}
                          dy={4}
                          fontSize={11}
                          className="fill-foreground"
                          key={`${s.key}-end`}
                        >
                          {format(p.value)}
                        </text>
                      ) : (
                        <g key={`${s.key}-${p.index}`} />
                      )
                    }
                  />
                );
              })}
            </LineChart>
          </ResponsiveContainer>
        </div>
      )}
    </div>
  );
}

/** The marks as a list: what the thin lines in the charts stand for. */
function Events({ events }: { events: MetricsEvent[] }) {
  const known = events.filter((e) => EVENT[e.kind]);
  if (known.length === 0) return null;
  return (
    <div className="flex flex-col gap-1.5">
      <h3 className="text-sm font-medium">What the vertical lines mark</h3>
      <ul className="flex flex-col gap-1 text-xs">
        {known
          .slice()
          .reverse()
          .slice(0, 40)
          .map((e, i) => {
            const kind = EVENT[e.kind];
            const Icon = kind.icon;
            return (
              <li key={`${e.t}-${i}`} className="flex items-center gap-2">
                <Icon
                  className="size-3.5 shrink-0"
                  style={{ color: kind.crash ? CRITICAL : MARK }}
                  aria-hidden
                />
                <span className="font-mono text-muted-foreground">{fullTime(e.t)}</span>
                <span className={kind.crash ? "font-medium" : undefined}>{kind.label}</span>
              </li>
            );
          })}
      </ul>
      {known.length > 40 && (
        <p className="text-xs text-muted-foreground">
          The 40 latest of {known.length}; the Automation tab has the whole history.
        </p>
      )}
    </div>
  );
}

/** The same numbers as a table, for whoever cannot or would rather not read a chart. */
function Numbers({ rows, resolution }: { rows: Row[]; resolution: number }) {
  const measured = rows.filter((r) => r.cpu != null);
  // A day of points is thousands of rows; every nth keeps the table readable.
  const stride = Math.max(1, Math.ceil(measured.length / 240));
  const shown = measured.filter((_, i) => i % stride === 0 || i === measured.length - 1);
  return (
    <details className="text-sm">
      <summary className="cursor-pointer text-muted-foreground">Show the numbers as a table</summary>
      <p className="mt-2 text-xs text-muted-foreground">
        {resolution === 15 ? "One measurement every 15 seconds" : "Averages over five minutes"}
        {stride > 1 && `, every ${stride}${stride === 2 ? "nd" : stride === 3 ? "rd" : "th"} row shown`}.
      </p>
      <div className="mt-2 max-h-96 overflow-auto">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Time</TableHead>
              <TableHead className="text-right">CPU</TableHead>
              <TableHead className="text-right">Memory</TableHead>
              <TableHead className="text-right">Frame rate</TableHead>
              <TableHead className="text-right">Lowest</TableHead>
              <TableHead className="text-right">Players</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {shown.reverse().map((r) => (
              <TableRow key={r.t}>
                <TableCell className="font-mono text-xs whitespace-nowrap">{fullTime(r.t)}</TableCell>
                <TableCell className="text-right tabular-nums">{formatCpuPercent(r.cpu ?? undefined)}</TableCell>
                <TableCell className="text-right tabular-nums">{formatBytes(r.mem ?? undefined)}</TableCell>
                <TableCell className="text-right tabular-nums">{r.fps != null ? r.fps.toFixed(0) : "—"}</TableCell>
                <TableCell className="text-right tabular-nums">
                  {r.fpsMin != null ? r.fpsMin.toFixed(0) : "—"}
                </TableCell>
                <TableCell className="text-right tabular-nums">
                  {r.players != null ? Math.round(r.players) : "—"}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    </details>
  );
}

/**
 * A server's history: what its process used and how the game ran, over the
 * last hour to the last month. Each measure has a chart of its own on the same
 * time axis, because they have nothing in common but the time.
 */
export default function MetricsTab({ serverId }: { serverId: number }) {
  const [range, setRange] = useState<RangeId>("1h");
  const seconds = RANGES.find((r) => r.id === range)!.seconds;

  const history = useQuery({
    queryKey: ["serverMetrics", serverId, range],
    queryFn: () => {
      const to = Math.floor(Date.now() / 1000);
      return api.getServerMetrics(serverId, to - seconds, to);
    },
    // A short stretch moves every 15 seconds; a long one every five minutes.
    refetchInterval: seconds <= 6 * 3600 ? 30_000 : 300_000,
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[2] === range ? previous : undefined,
  });

  const data = history.data;
  const rows = useMemo(() => (data ? toRows(data.points, data.resolution) : []), [data]);
  const averaged = data?.resolution === 300;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">History</CardTitle>
        <CardDescription>
          What the server's process used and how the game ran. The server is measured every 15
          seconds while it runs; stretches longer than 6 hours, and anything older than a day,
          are shown as averages over five minutes. A gap in a line is time the server was not
          running, or for frame rate and players, time its add-on did not report.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-6">
        <div className="flex flex-wrap items-center gap-2" role="group" aria-label="Time shown">
          {RANGES.map((r) => (
            <Button
              key={r.id}
              type="button"
              size="sm"
              variant={r.id === range ? "default" : "outline"}
              aria-pressed={r.id === range}
              onClick={() => setRange(r.id)}
            >
              {r.label}
            </Button>
          ))}
          {history.isFetching && <Loader2 className="size-4 animate-spin text-muted-foreground" />}
        </div>

        {history.isLoading ? (
          <Loader2 className="size-5 animate-spin text-muted-foreground" />
        ) : history.isError || !data ? (
          <QueryError
            what="the server's history"
            error={history.error}
            onRetry={() => history.refetch()}
            retrying={history.isFetching}
          />
        ) : rows.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            Nothing was measured in this time. The history starts when the server first runs
            under a version of Ideal that keeps one, and is kept for the number of days set under
            Settings → Problem checks.
          </p>
        ) : (
          <>
            <Chart
              title="CPU"
              hint={
                averaged
                  ? "of one core, average of five minutes; 200% is two cores busy"
                  : "of one core; 200% is two cores busy"
              }
              rows={rows}
              from={data.from}
              to={data.to}
              events={data.events}
              series={[
                {
                  key: "cpu",
                  label: averaged ? "average" : "CPU",
                  color: SERIES_1,
                  also: averaged ? { key: "cpuMax", label: "highest" } : undefined,
                },
              ]}
              format={(v) => formatCpuPercent(v)}
              formatTick={(v) => `${Math.round(v)}%`}
              atLeast={100}
              whenEmpty="No CPU figures in this time."
            />
            <Chart
              title="Memory"
              hint={averaged ? "the process's own, average of five minutes" : "the process's own"}
              rows={rows}
              from={data.from}
              to={data.to}
              events={data.events}
              series={[
                {
                  key: "mem",
                  label: averaged ? "average" : "memory",
                  color: SERIES_1,
                  also: averaged ? { key: "memMax", label: "highest" } : undefined,
                },
              ]}
              format={(v) => formatBytes(v)}
              formatTick={(v) => `${+(v / GIB).toFixed(2)} GiB`}
              unit={GIB}
              atLeast={GIB}
              whenEmpty="No memory figures in this time."
            />
            <Chart
              title="Server frame rate"
              hint="frames per second, as the game reports it while a mission runs"
              rows={rows}
              from={data.from}
              to={data.to}
              events={data.events}
              series={[
                { key: "fps", label: averaged ? "average" : "frame rate", color: SERIES_1 },
                { key: "fpsMin", label: "lowest", color: SERIES_2 },
              ]}
              format={(v) => v.toFixed(0)}
              atLeast={50}
              whenEmpty="The server add-on reported no frame rate in this time: no mission was running, or the add-on is off."
            />
            <Chart
              title="Players"
              hint={averaged ? "the most within each five minutes" : "connected, headless clients not counted"}
              rows={rows}
              from={data.from}
              to={data.to}
              events={data.events}
              series={[{ key: "players", label: "players", color: SERIES_1 }]}
              format={(v) => String(Math.round(v))}
              step
              whole
              atLeast={4}
              whenEmpty="The server add-on reported no player count in this time."
            />
            <Events events={data.events} />
            <Numbers rows={rows} resolution={data.resolution} />
          </>
        )}
      </CardContent>
    </Card>
  );
}
