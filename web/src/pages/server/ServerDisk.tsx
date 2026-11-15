import { useQuery } from "@tanstack/react-query";
import { File, Folder, Loader2 } from "lucide-react";
import { api } from "@/lib/api";
import { formatSize } from "@/lib/utils";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { QueryError } from "@/components/QueryError";

/**
 * What a server's own folder takes on disk, largest first. Mods and the game
 * are linked into the folder and count as nothing: this is what the server
 * wrote itself, logs above all.
 */
export function ServerDisk({ serverId }: { serverId: number }) {
  const disk = useQuery({
    queryKey: ["serverDisk", serverId],
    queryFn: () => api.getServerDisk(serverId),
    staleTime: 30_000,
  });
  const d = disk.data;
  const largest = d?.entries[0]?.bytes ?? 0;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">
          Disk usage{d ? `: ${formatSize(d.totalBytes)}` : ""}
        </CardTitle>
        <CardDescription>
          What this server's own folder holds. Mods and the game are linked in rather than copied
          and are not counted here.
        </CardDescription>
      </CardHeader>
      <CardContent>
        {disk.isLoading ? (
          <Loader2 className="size-5 animate-spin text-muted-foreground" />
        ) : disk.isError || !d ? (
          <QueryError
            what="the folder's size"
            error={disk.error}
            onRetry={() => disk.refetch()}
            retrying={disk.isFetching}
          />
        ) : d.entries.length === 0 ? (
          <p className="text-sm text-muted-foreground">The folder is empty so far.</p>
        ) : (
          <ul className="flex flex-col gap-1.5 text-sm">
            {d.entries.map((e) => (
              <li key={e.name} className="flex items-center gap-2">
                {e.isDir ? (
                  <Folder className="size-3.5 shrink-0 text-muted-foreground" />
                ) : (
                  <File className="size-3.5 shrink-0 text-muted-foreground" />
                )}
                <span className="w-40 shrink-0 truncate font-mono text-xs" title={e.name}>
                  {e.name}
                </span>
                <span className="h-1.5 min-w-0 flex-1 overflow-hidden rounded-full bg-muted">
                  <span
                    className="block h-full rounded-full"
                    style={{
                      width: `${largest > 0 ? Math.max(1, (e.bytes / largest) * 100) : 0}%`,
                      backgroundColor: "var(--primary)",
                    }}
                  />
                </span>
                <span className="w-20 shrink-0 text-right tabular-nums text-muted-foreground">
                  {formatSize(e.bytes)}
                </span>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}
