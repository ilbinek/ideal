import { useRef } from "react";
import { useServers } from "@/hooks/useServers";
import {
  formatBytes,
  formatCpuPercent,
  formatBytesPerSec,
  formatDuration,
  cpuGaugeFill,
  memoryGaugeFill,
  formatMemoryOfHost,
} from "@/lib/utils";
import { HalfCircleGauge } from "@/components/HalfCircleGauge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import type { ProcessMetrics } from "@/lib/types";

function useNetPeak(bps: number): number {
  const floor = 1024 * 1024; // 1 MiB/s so quiet links still show motion
  const peakRef = useRef(floor);
  if (Number.isFinite(bps) && bps > peakRef.current) {
    peakRef.current = bps;
  }
  return Math.max(peakRef.current, floor);
}

function ProcessMetricsStrip({ metrics }: { metrics?: ProcessMetrics }) {
  const recv = metrics?.netRecvBytesPerSec ?? 0;
  const sent = metrics?.netSentBytesPerSec ?? 0;
  const recvPeak = useNetPeak(recv);
  const sentPeak = useNetPeak(sent);
  if (!metrics) return null;

  const cpuFill = cpuGaugeFill(metrics.cpuPercent, metrics.cpuCount);
  const hostCpuFill = Math.min(1, Math.max(0, (metrics.hostCpuPercent ?? 0) / 100));
  const memFill = memoryGaugeFill(metrics.memoryBytes, metrics.memoryTotalBytes);
  const hostMemFill = memoryGaugeFill(metrics.memoryUsedBytes, metrics.memoryTotalBytes);
  const memPct = formatMemoryOfHost(metrics.memoryBytes, metrics.memoryTotalBytes);
  const cores = metrics.cpuCount > 0 ? metrics.cpuCount : 1;

  return (
    <div className="flex flex-wrap items-end gap-4 sm:gap-6">
      <HalfCircleGauge
        value={cpuFill}
        hostValue={hostCpuFill}
        label="CPU"
        display={formatCpuPercent(metrics.cpuPercent)}
        detail={`host ${formatCpuPercent(metrics.hostCpuPercent)} · ${cores}c`}
      />
      <HalfCircleGauge
        value={memFill}
        hostValue={hostMemFill}
        label="Memory"
        display={memPct}
        detail={`${formatBytes(metrics.memoryUsedBytes)} / ${formatBytes(metrics.memoryTotalBytes)} host`}
      />
      <HalfCircleGauge
        value={recv / recvPeak}
        label="Net ↓"
        display={formatBytesPerSec(recv)}
        detail="host RX"
      />
      <HalfCircleGauge
        value={sent / sentPeak}
        label="Net ↑"
        display={formatBytesPerSec(sent)}
        detail="host TX"
      />
      <div className="mb-1 flex flex-col gap-0.5 pb-1 text-sm">
        <span className="text-xs font-medium text-muted-foreground">Threads</span>
        <span className="text-lg font-semibold tabular-nums leading-none">{metrics.threads}</span>
      </div>
    </div>
  );
}

export function LiveMetricsCard({ serverId }: { serverId: number }) {
  const { statusFor } = useServers();
  const live = statusFor(serverId);
  const status = live?.status;
  const show =
    (status === "running" || status === "starting" || status === "stopping") &&
    !!live?.metrics;
  if (!show || !live?.metrics) return null;

  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-base">Process</CardTitle>
        <CardDescription>
          Live stats for PID {live.pid > 0 ? live.pid : "—"}
          {live.uptime > 0 ? ` · up ${formatDuration(live.uptime)}` : ""}
          {" · "}grey = host total · network is host-wide
        </CardDescription>
      </CardHeader>
      <CardContent>
        <ProcessMetricsStrip metrics={live.metrics} />
      </CardContent>
    </Card>
  );
}
