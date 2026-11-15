import { useRef } from "react";
import { ChevronRight } from "lucide-react";
import { cn, formatDuration } from "@/lib/utils";
import type { ExitSummary } from "@/lib/types";

/** Reads the crash summary stored as JSON text with a history entry or a problem. */
export function parseExitSummary(data: string | undefined): ExitSummary | null {
  if (!data) return null;
  try {
    const parsed = JSON.parse(data) as Partial<ExitSummary> | null;
    if (!parsed || typeof parsed.reason !== "string") return null;
    return {
      exitCode: parsed.exitCode,
      signal: parsed.signal,
      reason: parsed.reason,
      uptimeSec: parsed.uptimeSec ?? 0,
      logFile: parsed.logFile,
      logTail: parsed.logTail ?? [],
      dumps: parsed.dumps ?? [],
    };
  } catch {
    return null;
  }
}

/**
 * How a server ended when nobody asked it to: what the system reported, how long
 * it had been up, the crash dumps it left and the last lines of its log. Folded
 * away by default, since a history can hold many of these.
 */
export function ExitSummaryDetails({
  data,
  className,
}: {
  data: string | undefined;
  className?: string;
}) {
  const logRef = useRef<HTMLPreElement>(null);
  const summary = parseExitSummary(data);
  if (!summary) return null;
  const tail = summary.logTail ?? [];
  const dumps = summary.dumps ?? [];

  return (
    <details
      className={cn("group text-xs", className)}
      onToggle={(e) => {
        // What killed the server is at the end of the log, so start there.
        const log = logRef.current;
        if (e.currentTarget.open && log) log.scrollTop = log.scrollHeight;
      }}
    >
      <summary className="flex w-fit cursor-pointer list-none items-center gap-1 rounded-sm text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring [&::-webkit-details-marker]:hidden">
        <ChevronRight className="size-3.5 transition-transform group-open:rotate-90" />
        Crash details
      </summary>
      <div className="mt-2 flex flex-col gap-2 rounded-md border border-border bg-background p-3">
        <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
          <dt className="text-muted-foreground">Ended</dt>
          <dd className="break-words">{summary.reason}</dd>
          {summary.uptimeSec > 0 && (
            <>
              <dt className="text-muted-foreground">Had been up</dt>
              <dd>{formatDuration(summary.uptimeSec)}</dd>
            </>
          )}
          {dumps.length > 0 && (
            <>
              <dt className="text-muted-foreground">Crash dumps</dt>
              <dd className="break-all font-mono">{dumps.join(", ")}</dd>
            </>
          )}
        </dl>
        {tail.length > 0 ? (
          <div>
            <p className="mb-1 text-muted-foreground">
              Last lines of <span className="font-mono">{summary.logFile}</span>
            </p>
            <pre
              ref={logRef}
              className="max-h-72 overflow-auto whitespace-pre-wrap break-words rounded-md bg-secondary/50 p-2 font-mono text-[11px] leading-relaxed"
            >
              {tail.join("\n")}
            </pre>
          </div>
        ) : (
          <p className="text-muted-foreground">The server had written no log to read from.</p>
        )}
      </div>
    </details>
  );
}
