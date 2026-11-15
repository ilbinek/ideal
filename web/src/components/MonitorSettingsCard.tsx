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

  useEffect(() => {
    if (data) setLowDiskWarnGb(data.lowDiskWarnGb);
  }, [data]);

  const save = useMutation({
    mutationFn: () => api.saveMonitorSettings({ lowDiskWarnGb }),
    onSuccess: (saved) => {
      toast.success("Problem checks saved");
      queryClient.setQueryData(["settings", "monitor"], saved);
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
