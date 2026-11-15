import { useQuery } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { api } from "@/lib/api";
import { formatSize } from "@/lib/utils";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { QueryError } from "@/components/QueryError";

function Line({ label, value, note }: { label: string; value: string; note?: string }) {
  return (
    <div className="flex items-baseline justify-between gap-3">
      <span className="text-muted-foreground">{label}</span>
      <span className="text-right">
        <span className="font-medium tabular-nums">{value}</span>
        {note && <span className="ml-2 text-xs text-muted-foreground">{note}</span>}
      </span>
    </div>
  );
}

/** How full the disk that holds Ideal's data is, and what of it mods and branches take. */
export function StorageCard() {
  const disk = useQuery({
    queryKey: ["disk"],
    queryFn: () => api.getDisk(),
    refetchInterval: 60_000,
  });
  const d = disk.data;

  const used = d ? Math.max(0, d.totalBytes - d.freeBytes) : 0;
  const pct = (bytes: number) => (d && d.totalBytes > 0 ? (bytes / d.totalBytes) * 100 : 0);
  const content = d ? d.modsBytes + d.branchesBytes : 0;
  const belowReserve = !!d && d.reserveBytes > 0 && d.freeBytes < d.reserveBytes;
  const belowWarn = !!d && d.warnBytes > 0 && d.freeBytes < d.warnBytes;

  return (
    <Card className="max-w-xl">
      <CardHeader>
        <CardTitle className="text-base">Storage</CardTitle>
        <CardDescription>
          The disk that holds Ideal's data folder: mods, branches and servers.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3 text-sm">
        {disk.isLoading ? (
          <Loader2 className="size-5 animate-spin text-muted-foreground" />
        ) : disk.isError || !d ? (
          <QueryError
            what="the disk's free space"
            error={disk.error}
            onRetry={() => disk.refetch()}
            retrying={disk.isFetching}
          />
        ) : (
          <>
            <div
              className="flex h-3 w-full overflow-hidden rounded-full bg-muted"
              role="img"
              aria-label={`${formatSize(d.freeBytes)} free of ${formatSize(d.totalBytes)}`}
            >
              <div
                style={{ width: `${pct(d.modsBytes)}%`, backgroundColor: "var(--primary)" }}
                title={`Mods: ${formatSize(d.modsBytes)}`}
              />
              <div
                style={{ width: `${pct(d.branchesBytes)}%`, backgroundColor: "var(--info)" }}
                title={`Branches: ${formatSize(d.branchesBytes)}`}
              />
              <div
                style={{
                  width: `${pct(Math.max(0, used - content))}%`,
                  backgroundColor: "var(--muted-foreground)",
                  opacity: 0.45,
                }}
                title={`Everything else on the disk: ${formatSize(Math.max(0, used - content))}`}
              />
            </div>
            <p className={belowReserve ? "font-medium text-destructive" : belowWarn ? "font-medium text-warning" : ""}>
              {formatSize(d.freeBytes)} free of {formatSize(d.totalBytes)}
              {belowReserve
                ? ". That is less than the space kept free, so nothing is downloaded or installed until there is more."
                : belowWarn
                  ? ". That is below the warning level."
                  : "."}
            </p>
            <div className="flex flex-col gap-1.5">
              <Line
                label="Mods"
                value={formatSize(d.modsBytes)}
                note={`${d.modsCount} downloaded`}
              />
              <Line
                label="Branches"
                value={formatSize(d.branchesBytes)}
                note={`${d.branchesCount} installed`}
              />
              <Line
                label="Everything else on this disk"
                value={formatSize(Math.max(0, used - content))}
              />
              <Line
                label="Kept free"
                value={d.reserveBytes > 0 ? formatSize(d.reserveBytes) : "nothing"}
                note="set under Problem checks"
              />
            </div>
            {d.unmeasured > 0 && (
              <p className="text-xs text-muted-foreground">
                {d.unmeasured} item{d.unmeasured === 1 ? " has" : "s have"} not been measured yet;
                the sums leave {d.unmeasured === 1 ? "it" : "them"} out. Content downloaded before
                sizes were recorded is measured in the background after a start.
              </p>
            )}
            <p className="text-xs text-muted-foreground">
              An updated mod or branch keeps its previous version on disk while a running server
              still uses it, so the disk can hold more than these sums for a while.
            </p>
          </>
        )}
      </CardContent>
    </Card>
  );
}
