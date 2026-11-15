import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import {
  AlertTriangle,
  ChevronDown,
  ChevronRight,
  Loader2,
  PauseCircle,
  RotateCw,
  X,
} from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { QueueItem } from "@/lib/types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Progress } from "@/components/ui/progress";
import { useToast } from "@/components/ui/toast";
import { useDownloads } from "@/hooks/useDownloads";

/** True while a queue item has not ended: waiting, running, or due another try. */
export function isPending(item?: QueueItem): boolean {
  return (
    item?.status === "queued" || item?.status === "downloading" || item?.status === "retrying"
  );
}

function clock(iso?: string): string {
  if (!iso) return "";
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return "";
  return at.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

/** What the list shows first: what is happening, then what needs a decision. */
const ORDER: Record<QueueItem["status"], number> = {
  downloading: 0,
  retrying: 1,
  error: 2,
  queued: 3,
  done: 4,
};

function StatusBadge({ item }: { item: QueueItem }) {
  switch (item.status) {
    case "downloading":
      return <Badge variant="default">Downloading</Badge>;
    case "retrying":
      return <Badge variant="warning">Retrying</Badge>;
    case "error":
      return <Badge variant="destructive">Failed</Badge>;
    case "done":
      return <Badge variant="success">Done</Badge>;
    default:
      return <Badge variant="secondary">Queued</Badge>;
  }
}

function QueueRow({ item }: { item: QueueItem }) {
  const toast = useToast();
  const onError = (what: string) => (e: unknown) =>
    toast.error(what, e instanceof ApiError ? e.message : undefined);

  const cancel = useMutation({
    mutationFn: () => api.cancelDownload(item.id),
    onError: onError("Could not cancel"),
  });
  const retry = useMutation({
    mutationFn: () => api.retryDownload(item.id),
    onError: onError("Could not retry"),
  });
  const dismiss = useMutation({
    mutationFn: () => api.dismissDownload(item.id),
    onError: onError("Could not dismiss"),
  });

  let detail = item.message;
  if (item.status === "downloading" && item.fileName) detail = `${item.message} ${item.fileName}`;
  if (item.status === "retrying") {
    const at = clock(item.nextAttemptAt);
    detail = `${item.message}. Attempt ${item.attempts} failed${at ? `; next try at ${at}` : ""}.`;
  }
  if (item.status === "queued" && !item.message) detail = "Waiting";

  return (
    <li className="flex flex-col gap-1.5 border-b border-border px-3 py-2 last:border-b-0">
      <div className="flex items-center gap-2">
        <span className="min-w-0 flex-1 truncate text-sm font-medium" title={item.name}>
          {item.name}
        </span>
        <StatusBadge item={item} />
        {(item.status === "error" || item.status === "retrying") && (
          <Button
            size="sm"
            variant="outline"
            disabled={retry.isPending}
            onClick={() => retry.mutate()}
            title={
              item.status === "retrying"
                ? "Do not wait for the next try"
                : "Put it back into the queue"
            }
          >
            <RotateCw className="size-3.5" />
            {item.status === "retrying" ? "Retry now" : "Retry"}
          </Button>
        )}
        {isPending(item) ? (
          <Button
            size="icon"
            variant="ghost"
            disabled={cancel.isPending}
            onClick={() => cancel.mutate()}
            title={item.status === "downloading" ? "Stop this download" : "Take out of the queue"}
            aria-label={`Cancel the download of ${item.name}`}
          >
            <X className="size-4" />
          </Button>
        ) : (
          item.status === "error" && (
            <Button
              size="icon"
              variant="ghost"
              disabled={dismiss.isPending}
              onClick={() => dismiss.mutate()}
              title="Remove from this list"
              aria-label={`Dismiss the failed download of ${item.name}`}
            >
              <X className="size-4" />
            </Button>
          )
        )}
      </div>
      {item.status === "downloading" && <Progress value={item.percentage} />}
      {detail && (
        <p
          className={
            item.status === "error"
              ? "break-words text-xs text-destructive"
              : "truncate text-xs text-muted-foreground"
          }
          title={detail}
        >
          {detail}
        </p>
      )}
    </li>
  );
}

/**
 * The download queue: what is running, waiting and failed, with the means to
 * stop, retry and clear. It is not shown while the queue is empty.
 */
export function DownloadQueue() {
  const toast = useToast();
  const { snapshot } = useDownloads();
  const [open, setOpen] = useState<boolean | null>(null);
  const onError = (what: string) => (e: unknown) =>
    toast.error(what, e instanceof ApiError ? e.message : undefined);

  const cancelAll = useMutation({
    mutationFn: () => api.cancelAllDownloads(),
    onSuccess: (res) => toast.success(`Cancelled ${res.cancelled} download(s)`),
    onError: onError("Could not cancel"),
  });
  const retryFailed = useMutation({
    mutationFn: () => api.retryFailedDownloads(),
    onError: onError("Could not retry"),
  });
  const dismissFailed = useMutation({
    mutationFn: () => api.dismissFailedDownloads(),
    onError: onError("Could not dismiss"),
  });

  if (snapshot.total === 0) return null;

  const items = [...snapshot.items].sort((a, b) => ORDER[a.status] - ORDER[b.status]);
  const active = snapshot.items.filter((i) => i.status === "downloading").length;
  const waiting = snapshot.items.filter((i) => i.status === "queued").length;
  const retrying = snapshot.items.filter((i) => i.status === "retrying").length;
  const failed = snapshot.failed;
  const ended = snapshot.done;

  // Open by itself while there is something to decide; the admin's own choice wins.
  const expanded = open ?? (failed > 0 || !!snapshot.paused || snapshot.total <= 6);

  let title: string;
  if (snapshot.paused) title = "Downloads are paused";
  else if (snapshot.processing) title = "Downloading";
  else if (failed > 0) title = `${failed} download${failed === 1 ? "" : "s"} failed`;
  else title = "Queue finished";

  const parts: string[] = [];
  if (active > 0) parts.push(`${active} running`);
  if (waiting > 0) parts.push(`${waiting} waiting`);
  if (retrying > 0) parts.push(`${retrying} to be retried`);
  if (snapshot.processing && failed > 0) parts.push(`${failed} failed`);

  return (
    <Card>
      <CardContent className="flex flex-col gap-3 p-4 sm:p-5">
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            className="flex min-w-0 flex-1 items-center gap-2 text-left text-sm font-medium"
            onClick={() => setOpen(!expanded)}
            aria-expanded={expanded}
          >
            {expanded ? (
              <ChevronDown className="size-4 shrink-0" />
            ) : (
              <ChevronRight className="size-4 shrink-0" />
            )}
            {snapshot.paused ? (
              <PauseCircle className="size-4 shrink-0 text-warning" />
            ) : !snapshot.processing && failed > 0 ? (
              <AlertTriangle className="size-4 shrink-0 text-destructive" />
            ) : snapshot.processing ? (
              <Loader2 className="size-4 shrink-0 animate-spin text-muted-foreground" />
            ) : null}
            <span>{title}</span>
            {parts.length > 0 && (
              <span className="truncate font-normal text-muted-foreground">{parts.join(", ")}</span>
            )}
          </button>
          <span className="text-sm text-muted-foreground">
            {ended}/{snapshot.total}
          </span>
          {failed > 0 && (
            <>
              <Button
                size="sm"
                variant="outline"
                disabled={retryFailed.isPending}
                onClick={() => retryFailed.mutate()}
              >
                <RotateCw className="size-3.5" /> Retry failed
              </Button>
              <Button
                size="sm"
                variant="ghost"
                disabled={dismissFailed.isPending}
                onClick={() => dismissFailed.mutate()}
              >
                Dismiss failed
              </Button>
            </>
          )}
          {snapshot.processing && (
            <Button
              size="sm"
              variant="outline"
              disabled={cancelAll.isPending}
              onClick={() => cancelAll.mutate()}
            >
              <X className="size-3.5" /> Cancel all
            </Button>
          )}
        </div>

        {snapshot.paused && (
          <p className="rounded-md border border-warning/30 bg-warning/10 px-3 py-2 text-sm">
            {snapshot.paused.charAt(0).toUpperCase() + snapshot.paused.slice(1)}. Nothing is
            marked as failed: the queue waits and tries again by itself, and at once after a Steam
            login or when you queue or retry something.
          </p>
        )}

        <Progress
          value={snapshot.total ? (ended / snapshot.total) * 100 : 0}
          variant={snapshot.processing ? "default" : failed > 0 ? "error" : "success"}
        />

        {expanded && (
          <ul className="max-h-80 overflow-y-auto rounded-md border border-border">
            {items.map((item) => (
              <QueueRow key={item.id} item={item} />
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}
