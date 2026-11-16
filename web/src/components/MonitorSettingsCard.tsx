import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useToast } from "@/components/ui/toast";

/** Thresholds of Ideal's own health checks. Saves separately from the rest of Settings. */
export function MonitorSettingsCard() {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { data, isError } = useQuery({
    queryKey: ["settings", "monitor"],
    queryFn: () => api.getMonitorSettings(),
  });

  const [lowDiskWarnGb, setLowDiskWarnGb] = useState(10);
  const [diskReserveGb, setDiskReserveGb] = useState(2);
  const [frozenAfterMin, setFrozenAfterMin] = useState(5);
  const [playerLogDays, setPlayerLogDays] = useState(90);
  const [metricsDays, setMetricsDays] = useState(7);

  useEffect(() => {
    if (data) {
      setLowDiskWarnGb(data.lowDiskWarnGb);
      setDiskReserveGb(data.diskReserveGb);
      setFrozenAfterMin(Math.max(1, Math.round(data.frozenAfterSec / 60)));
      setPlayerLogDays(data.playerLogDays);
      setMetricsDays(data.metricsRetentionDays);
    }
  }, [data]);

  const save = useMutation({
    mutationFn: () =>
      api.saveMonitorSettings({
        lowDiskWarnGb,
        diskReserveGb,
        frozenAfterSec: frozenAfterMin * 60,
        playerLogDays,
        metricsRetentionDays: metricsDays,
      }),
    onSuccess: (saved) => {
      toast.success("Problem checks saved");
      queryClient.setQueryData(["settings", "monitor"], saved);
      queryClient.invalidateQueries({ queryKey: ["disk"] });
    },
    onError: (e) =>
      toast.error("Failed to save", e instanceof ApiError ? e.message : undefined),
  });

  return (
    <Card className="max-w-xl">
      <CardHeader>
        <CardTitle className="text-base">Problem checks</CardTitle>
        <CardDescription>
          What Ideal watches on its own and reports on the Problems page and to Discord.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4 text-sm">
        <div className="flex flex-col gap-2">
          <Label htmlFor="monitor-low-disk">Warn when free disk space drops below (GB)</Label>
          <Input
            id="monitor-low-disk"
            type="number"
            min={0}
            max={10000}
            className="max-w-40"
            value={lowDiskWarnGb}
            onChange={(e) => setLowDiskWarnGb(Math.max(0, Math.floor(Number(e.target.value) || 0)))}
          />
          <p className="text-xs text-muted-foreground">
            Checked every minute on the disk that holds Ideal's data folder. 0 turns the warning off.
          </p>
        </div>
        <div className="flex flex-col gap-2">
          <Label htmlFor="monitor-disk-reserve">Space that downloads leave free (GB)</Label>
          <Input
            id="monitor-disk-reserve"
            type="number"
            min={0}
            max={10000}
            className="max-w-40"
            value={diskReserveGb}
            onChange={(e) => setDiskReserveGb(Math.max(0, Math.floor(Number(e.target.value) || 0)))}
          />
          <p className="text-xs text-muted-foreground">
            A mod download or branch install that would leave less than this free is not started,
            and says how much it needs. A full disk stops running servers from writing logs and
            can corrupt the database. 0 turns the check off.
          </p>
        </div>
        <div className="flex flex-col gap-2">
          <Label htmlFor="monitor-frozen-after">Call a server frozen after (minutes)</Label>
          <Input
            id="monitor-frozen-after"
            type="number"
            min={1}
            max={60}
            className="max-w-40"
            value={frozenAfterMin}
            onChange={(e) =>
              setFrozenAfterMin(Math.min(60, Math.max(1, Math.floor(Number(e.target.value) || 1))))
            }
          />
          <p className="text-xs text-muted-foreground">
            A server in a mission whose game loop gives no sign of life for this long is marked
            as frozen and reported. Ideal does not restart it. This needs the server add-on.
          </p>
        </div>
        <div className="flex flex-col gap-2">
          <Label htmlFor="monitor-player-log-days">Keep the player logs for (days)</Label>
          <Input
            id="monitor-player-log-days"
            type="number"
            min={1}
            max={3650}
            className="max-w-40"
            value={playerLogDays}
            onChange={(e) =>
              setPlayerLogDays(Math.min(3650, Math.max(1, Math.floor(Number(e.target.value) || 1))))
            }
          />
          <p className="text-xs text-muted-foreground">
            Each server's Players tab has a log of who was connected and when, with names and
            Steam IDs. An entry is deleted this many days after the player left.
          </p>
        </div>
        <div className="flex flex-col gap-2">
          <Label htmlFor="monitor-metrics-days">Keep the servers' history for (days)</Label>
          <Input
            id="monitor-metrics-days"
            type="number"
            min={1}
            max={365}
            className="max-w-40"
            value={metricsDays}
            onChange={(e) =>
              setMetricsDays(Math.min(365, Math.max(1, Math.floor(Number(e.target.value) || 1))))
            }
          />
          <p className="text-xs text-muted-foreground">
            Each server's History tab charts its CPU, memory, frame rate and players. Single
            measurements are kept for a day, five-minute averages for this long. A server takes
            a few tens of kilobytes per day of averages.
          </p>
        </div>
        {isError && <p className="text-xs text-destructive">Could not load these settings.</p>}
        <div>
          <Button type="button" disabled={save.isPending || !data} onClick={() => save.mutate()}>
            {save.isPending && <Loader2 className="size-4 animate-spin" />}
            Save problem checks
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}
