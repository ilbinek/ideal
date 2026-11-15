import { AlertTriangle, RotateCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

/**
 * Shown where a list or page failed to load, so a failed request is not mistaken
 * for "nothing here yet".
 */
export function QueryError({
  what,
  error,
  onRetry,
  retrying,
  className,
}: {
  /** What failed to load, e.g. "servers". */
  what: string;
  error: unknown;
  onRetry?: () => void;
  retrying?: boolean;
  className?: string;
}) {
  const message = error instanceof Error && error.message ? error.message : "";
  return (
    <div
      role="alert"
      className={cn(
        "flex flex-wrap items-center gap-3 rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm",
        className,
      )}
    >
      <AlertTriangle className="size-4 shrink-0 text-destructive" />
      <div className="min-w-0 flex-1">
        <p className="font-medium text-destructive">Could not load {what}.</p>
        {message && <p className="break-words text-xs text-muted-foreground">{message}</p>}
      </div>
      {onRetry && (
        <Button size="sm" variant="outline" onClick={onRetry} disabled={retrying}>
          <RotateCw className={cn("size-3.5", retrying && "animate-spin")} />
          Retry
        </Button>
      )}
    </div>
  );
}
