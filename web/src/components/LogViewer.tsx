import * as React from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ChevronDown, ChevronUp, FileSearch, Loader2, Search, X } from "lucide-react";
import { classifyLine, type LogLevel } from "@/lib/logLevels";
import { cn } from "@/lib/utils";
import type { LogMatch, LogSearchResult } from "@/lib/types";
import type { LogFileView } from "@/hooks/useLogFile";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export interface LogViewerProps {
  /** The log text to show: a loaded part of a file, or live output that grows. */
  text: string;
  /** Live output: the view follows the end unless the reader scrolls away. */
  live?: boolean;
  /** Shown instead of the log while there is nothing to show. */
  placeholder?: string;
  /**
   * Changes whenever `text` was replaced by something else (another file,
   * another part of the file), as opposed to having grown. The view then moves
   * to the end, or to `focusText`.
   */
  contentKey?: string | number;
  /** Byte offset of `text` in its file; a drop while the text grows means lines were added in front. */
  startOffset?: number;
  /** Search every line of the file on the server. Without it only what is loaded can be searched. */
  onSearchFile?: (query: string) => Promise<LogSearchResult>;
  /** Bring a line found by a whole-file search into view; it may lie outside what is loaded. */
  onJumpToMatch?: (match: LogMatch) => Promise<void> | void;
  /** Controls shown above and below the log, e.g. "Load earlier". */
  header?: React.ReactNode;
  footer?: React.ReactNode;
  className?: string;
}

const LEVEL_CLASS: Record<LogLevel, string> = {
  error: "border-destructive/70 text-destructive",
  warning: "border-warning/60 text-warning",
};

function highlight(line: string, query: string): React.ReactNode {
  if (!query) return line || " ";
  const lower = line.toLowerCase();
  const parts: React.ReactNode[] = [];
  let from = 0;
  for (let i = lower.indexOf(query); i >= 0 && parts.length < 200; i = lower.indexOf(query, from)) {
    if (i > from) parts.push(line.slice(from, i));
    parts.push(
      <mark key={i} className="rounded-sm bg-info/40 text-foreground">
        {line.slice(i, i + query.length)}
      </mark>,
    );
    from = i + query.length;
  }
  if (from < line.length) parts.push(line.slice(from));
  return parts;
}

/**
 * Shows a log with its problems marked, searchable, and fast however long it
 * is: only the lines on screen are in the page.
 */
export function LogViewer({
  text,
  live,
  placeholder,
  contentKey,
  startOffset,
  onSearchFile,
  onJumpToMatch,
  header,
  footer,
  className,
}: LogViewerProps) {
  const scrollRef = React.useRef<HTMLDivElement>(null);
  const [queryInput, setQueryInput] = React.useState("");
  const [problemsOnly, setProblemsOnly] = React.useState(false);
  const [follow, setFollow] = React.useState(true);
  const [cursor, setCursor] = React.useState<number | null>(null);
  const [fileSearch, setFileSearch] = React.useState<{
    query: string;
    loading: boolean;
    error: string;
    result: LogSearchResult | null;
  } | null>(null);
  const [focusText, setFocusText] = React.useState("");

  const query = queryInput.trim().toLowerCase();

  const lines = React.useMemo(() => {
    if (!text) return [];
    const split = text.split("\n");
    if (split[split.length - 1] === "") split.pop();
    return split.map((l) => (l.endsWith("\r") ? l.slice(0, -1) : l));
  }, [text]);

  const levels = React.useMemo(() => lines.map(classifyLine), [lines]);

  const counts = React.useMemo(() => {
    let error = 0;
    let warning = 0;
    for (const level of levels) {
      if (level === "error") error++;
      else if (level === "warning") warning++;
    }
    return { error, warning };
  }, [levels]);

  // rows[i] is the index into lines of the i-th line shown.
  const rows = React.useMemo(() => {
    const all = lines.map((_, i) => i);
    return problemsOnly ? all.filter((i) => levels[i] !== null) : all;
  }, [lines, levels, problemsOnly]);

  const matches = React.useMemo(() => {
    if (!query) return [];
    const out: number[] = [];
    rows.forEach((lineIndex, row) => {
      if (lines[lineIndex].toLowerCase().includes(query)) out.push(row);
    });
    return out;
  }, [rows, lines, query]);

  // What "next problem" steps through: errors, or warnings when there are no errors.
  const stepLevel: LogLevel | null = counts.error > 0 ? "error" : counts.warning > 0 ? "warning" : null;
  const problemRows = React.useMemo(() => {
    if (!stepLevel) return [];
    const out: number[] = [];
    rows.forEach((lineIndex, row) => {
      if (levels[lineIndex] === stepLevel) out.push(row);
    });
    return out;
  }, [rows, levels, stepLevel]);

  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 18,
    overscan: 40,
  });

  const goToRow = React.useCallback(
    (row: number) => {
      setFollow(false);
      setCursor(row);
      virtualizer.scrollToIndex(row, { align: "center" });
    },
    [virtualizer],
  );

  const step = (targets: number[], direction: 1 | -1) => {
    if (targets.length === 0) return;
    const from = cursor ?? (direction === 1 ? -1 : rows.length);
    const next =
      direction === 1
        ? (targets.find((r) => r > from) ?? targets[0])
        : ([...targets].reverse().find((r) => r < from) ?? targets[targets.length - 1]);
    goToRow(next);
  };

  // Where the view should be after the text changed.
  const prev = React.useRef({ contentKey, startOffset, lineCount: 0 });
  React.useLayoutEffect(() => {
    const before = prev.current;
    prev.current = { contentKey, startOffset, lineCount: lines.length };
    if (rows.length === 0) return;

    const replaced = before.contentKey !== contentKey || before.lineCount === 0;
    if (replaced) {
      setCursor(null);
      if (focusText) {
        const lineIndex = lines.findIndex((l) => l.startsWith(focusText));
        const row = lineIndex >= 0 ? rows.indexOf(lineIndex) : -1;
        setFocusText("");
        if (row >= 0) {
          setCursor(row);
          virtualizer.scrollToIndex(row, { align: "center" });
          return;
        }
      }
      virtualizer.scrollToIndex(rows.length - 1, { align: "end" });
      return;
    }

    const prepended =
      startOffset !== undefined &&
      before.startOffset !== undefined &&
      startOffset < before.startOffset &&
      lines.length > before.lineCount;
    if (prepended && !problemsOnly) {
      // Lines were added in front: keep looking at the line that was on top.
      const added = lines.length - before.lineCount;
      const top = virtualizer.getVirtualItems()[0]?.index ?? 0;
      virtualizer.scrollToIndex(top + added, { align: "start" });
      setCursor((c) => (c === null ? c : c + added));
      return;
    }

    if (live && follow) virtualizer.scrollToIndex(rows.length - 1, { align: "end" });
    // The view moves when the text does; the other values are read as they are then.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [lines, rows, contentKey]);

  // Scrolling up in a live log stops following; scrolling back to the end resumes.
  const onScroll = () => {
    const el = scrollRef.current;
    if (!el || !live) return;
    const atEnd = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
    setFollow((f) => (f === atEnd ? f : atEnd));
  };

  const runFileSearch = async () => {
    if (!onSearchFile || !queryInput.trim()) return;
    const q = queryInput.trim();
    setFileSearch({ query: q, loading: true, error: "", result: null });
    try {
      const result = await onSearchFile(q);
      setFileSearch({ query: q, loading: false, error: "", result });
    } catch (err) {
      setFileSearch({
        query: q,
        loading: false,
        error: err instanceof Error ? err.message : "Search failed",
        result: null,
      });
    }
  };

  const openMatch = async (match: LogMatch) => {
    const snippet = match.text.replace(/…$/, "").slice(0, 200);
    const lineIndex = lines.findIndex((l) => l.startsWith(snippet));
    const row = lineIndex >= 0 ? rows.indexOf(lineIndex) : -1;
    if (row >= 0) {
      goToRow(row);
      return;
    }
    if (!onJumpToMatch) return;
    setFollow(false);
    setFocusText(snippet);
    setProblemsOnly(false);
    await onJumpToMatch(match);
  };

  const matchPosition = cursor === null ? -1 : matches.indexOf(cursor);
  const items = virtualizer.getVirtualItems();

  return (
    <div className={cn("flex flex-col gap-2", className)}>
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-48 flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={queryInput}
            onChange={(e) => setQueryInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") step(matches, e.shiftKey ? -1 : 1);
              if (e.key === "Escape") setQueryInput("");
            }}
            placeholder={live ? "Search the live output…" : "Search the loaded part…"}
            aria-label="Search in the log"
            className="h-8 pl-8 pr-8 text-xs"
          />
          {queryInput && (
            <button
              type="button"
              className="absolute right-2 top-1/2 -translate-y-1/2 rounded-sm text-muted-foreground hover:text-foreground"
              onClick={() => setQueryInput("")}
              aria-label="Clear search"
            >
              <X className="size-3.5" />
            </button>
          )}
        </div>
        {query && (
          <div className="flex items-center gap-1 text-xs text-muted-foreground">
            <span className="tabular-nums">
              {matches.length === 0
                ? "no matches"
                : `${matchPosition >= 0 ? matchPosition + 1 : "–"} / ${matches.length}`}
            </span>
            <Button
              size="sm"
              variant="ghost"
              className="size-7 p-0"
              disabled={matches.length === 0}
              onClick={() => step(matches, -1)}
              title="Previous match (Shift+Enter)"
              aria-label="Previous match"
            >
              <ChevronUp className="size-3.5" />
            </Button>
            <Button
              size="sm"
              variant="ghost"
              className="size-7 p-0"
              disabled={matches.length === 0}
              onClick={() => step(matches, 1)}
              title="Next match (Enter)"
              aria-label="Next match"
            >
              <ChevronDown className="size-3.5" />
            </Button>
          </div>
        )}
        {onSearchFile && (
          <Button
            size="sm"
            variant="outline"
            disabled={!queryInput.trim() || fileSearch?.loading}
            onClick={() => void runFileSearch()}
            title="Search every line of the file, not only the part that is loaded"
          >
            {fileSearch?.loading ? (
              <Loader2 className="size-3.5 animate-spin" />
            ) : (
              <FileSearch className="size-3.5" />
            )}
            Whole file
          </Button>
        )}
        <div className="flex items-center gap-1 text-xs text-muted-foreground">
          <span>
            <span className={cn(counts.error > 0 && "text-destructive")}>
              {counts.error} error{counts.error === 1 ? "" : "s"}
            </span>
            {", "}
            <span className={cn(counts.warning > 0 && "text-warning")}>
              {counts.warning} warning{counts.warning === 1 ? "" : "s"}
            </span>
          </span>
          <Button
            size="sm"
            variant="ghost"
            className="size-7 p-0"
            disabled={problemRows.length === 0}
            onClick={() => step(problemRows, -1)}
            title={`Previous ${stepLevel ?? "error"}`}
            aria-label={`Previous ${stepLevel ?? "error"}`}
          >
            <ChevronUp className="size-3.5" />
          </Button>
          <Button
            size="sm"
            variant="ghost"
            className="size-7 p-0"
            disabled={problemRows.length === 0}
            onClick={() => step(problemRows, 1)}
            title={`Next ${stepLevel ?? "error"}`}
            aria-label={`Next ${stepLevel ?? "error"}`}
          >
            <ChevronDown className="size-3.5" />
          </Button>
        </div>
        <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
          <input
            type="checkbox"
            checked={problemsOnly}
            onChange={(e) => {
              setCursor(null);
              setProblemsOnly(e.target.checked);
            }}
          />
          Problems only
        </label>
        {live && (
          <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
            <input
              type="checkbox"
              checked={follow}
              onChange={(e) => {
                setFollow(e.target.checked);
                if (e.target.checked && rows.length > 0) {
                  virtualizer.scrollToIndex(rows.length - 1, { align: "end" });
                }
              }}
            />
            Follow
          </label>
        )}
      </div>

      {fileSearch && !fileSearch.loading && (
        <div className="rounded-md border border-border text-xs">
          <div className="flex items-center justify-between gap-2 border-b border-border px-2 py-1.5">
            <span className="min-w-0 truncate text-muted-foreground">
              {fileSearch.error
                ? fileSearch.error
                : fileSearch.result
                  ? `${fileSearch.result.total} line${fileSearch.result.total === 1 ? "" : "s"} in the whole file contain "${fileSearch.query}"${
                      fileSearch.result.truncated
                        ? `; showing the first ${fileSearch.result.matches.length}`
                        : ""
                    }`
                  : ""}
            </span>
            <button
              type="button"
              className="shrink-0 rounded-sm text-muted-foreground hover:text-foreground"
              onClick={() => setFileSearch(null)}
              aria-label="Close search results"
            >
              <X className="size-3.5" />
            </button>
          </div>
          {fileSearch.result && fileSearch.result.matches.length > 0 && (
            <ul className="max-h-40 overflow-auto font-mono">
              {fileSearch.result.matches.map((m) => (
                <li key={m.offset}>
                  <button
                    type="button"
                    className="flex w-full gap-2 px-2 py-0.5 text-left hover:bg-secondary"
                    onClick={() => void openMatch(m)}
                  >
                    <span className="shrink-0 tabular-nums text-muted-foreground">{m.line}</span>
                    <span className="min-w-0 truncate">{m.text}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      {header}

      <div
        ref={scrollRef}
        onScroll={onScroll}
        className="h-[500px] overflow-auto rounded-md bg-muted font-mono text-xs"
      >
        {rows.length === 0 ? (
          <p className="p-3 text-muted-foreground">
            {lines.length > 0 ? "No errors or warnings in this part of the log." : placeholder}
          </p>
        ) : (
          <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
            <div
              className="absolute left-0 top-0 w-full py-1"
              style={{ transform: `translateY(${items[0]?.start ?? 0}px)` }}
            >
              {items.map((item) => {
                const lineIndex = rows[item.index];
                const level = levels[lineIndex];
                return (
                  <div
                    key={item.key}
                    data-index={item.index}
                    ref={virtualizer.measureElement}
                    className={cn(
                      "whitespace-pre-wrap break-words border-l-2 border-transparent px-3 leading-[18px]",
                      level && LEVEL_CLASS[level],
                      item.index === cursor && "bg-info/15",
                    )}
                  >
                    {highlight(lines[lineIndex], query)}
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </div>

      {footer}
    </div>
  );
}

function megabytes(bytes: number): string {
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${Math.max(1, Math.round(bytes / 1024))} KB`;
}

function PartBar({
  label,
  action,
  loading,
  onLoad,
}: {
  label: string;
  action: string;
  loading: boolean;
  onLoad: () => void;
}) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-muted/50 px-2 py-1.5 text-xs text-muted-foreground">
      <span>{label}</span>
      <Button size="sm" variant="outline" disabled={loading} onClick={onLoad}>
        {loading && <Loader2 className="size-3.5 animate-spin" />}
        {action}
      </Button>
    </div>
  );
}

/**
 * The viewer of a log tab: live output while the process runs and the live view
 * is chosen, otherwise a file, loaded a part at a time from its end.
 */
export function LogPane({
  live,
  liveText,
  file,
  fileName,
  onSearchFile,
}: {
  live: boolean;
  liveText: string;
  file: LogFileView;
  /** The file being viewed, or null when none is chosen. */
  fileName: string | null;
  onSearchFile?: (query: string) => Promise<LogSearchResult>;
}) {
  if (live) {
    return (
      <LogViewer text={liveText} live contentKey="live" placeholder="Waiting for log output…" />
    );
  }
  return (
    <>
      {file.error && (
        <p className="mb-2 rounded-md border border-destructive/40 bg-destructive/10 px-2 py-1.5 text-xs text-destructive">
          {file.error}
        </p>
      )}
      <LogViewer
        text={file.text}
        contentKey={`${fileName ?? ""}:${file.version}`}
        startOffset={file.start}
        placeholder={
          !fileName
            ? "Select a log file"
            : file.loading
              ? "Loading…"
              : file.error
                ? "The log could not be loaded."
                : "This log is empty."
        }
        onSearchFile={fileName ? onSearchFile : undefined}
        onJumpToMatch={(match) => file.loadAround(match.offset)}
        header={
          file.hasEarlier ? (
            <PartBar
              label={`${megabytes(file.start)} before this part are not loaded.`}
              action="Load earlier"
              loading={file.loading}
              onLoad={file.loadEarlier}
            />
          ) : null
        }
        footer={
          file.hasLater ? (
            <PartBar
              label={`${megabytes(file.totalSize - file.end)} after this part are not loaded.`}
              action="Load later"
              loading={file.loading}
              onLoad={file.loadLater}
            />
          ) : null
        }
      />
    </>
  );
}
