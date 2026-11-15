import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { ArrowLeft, Download } from "lucide-react";
import { api } from "@/lib/api";
import { LogViewer } from "@/components/LogViewer";
import { PageHeader } from "@/components/PageHeader";
import { QueryError } from "@/components/QueryError";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import type { AppLogLine } from "@/lib/types";

/** How many lines the page keeps; older ones are in the downloadable file. */
const MAX_LINES = 5000;
const POLL_MS = 2000;

/**
 * Ideal's own log: what it did and what went wrong, which used to be visible
 * only on the console it was started from. The page shows the recent lines and
 * follows new ones; the download has everything that is still on disk.
 */
export function SystemLog() {
  const [lines, setLines] = useState<AppLogLine[]>([]);
  const [error, setError] = useState<unknown>(null);
  const latest = useRef(0);

  useEffect(() => {
    let stopped = false;
    let timer: number | undefined;

    const poll = async () => {
      try {
        const res = await api.getAppLog(latest.current);
        if (stopped) return;
        setError(null);
        if (res.latest < latest.current) {
          // Ideal was restarted and numbers its lines from the start again.
          latest.current = 0;
          setLines([]);
        } else if (res.lines.length > 0) {
          latest.current = res.lines[res.lines.length - 1].seq;
          setLines((prev) => [...prev, ...res.lines].slice(-MAX_LINES));
        }
      } catch (err) {
        if (!stopped) setError(err);
      }
      if (!stopped) timer = window.setTimeout(poll, POLL_MS);
    };
    void poll();

    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, []);

  const text = lines.map((l) => l.text).join("\n");

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title="Ideal's log"
        description="What Ideal itself logged: starts and stops, downloads, automation, and errors. Passwords, API keys and webhook addresses are removed before a line is kept. The download holds everything still on disk, up to about 30 MB."
        actions={
          <>
            <Button variant="outline" asChild>
              <Link to="/settings">
                <ArrowLeft className="size-4" /> Settings
              </Link>
            </Button>
            <Button variant="outline" asChild>
              <a href={api.appLogDownloadUrl} download>
                <Download className="size-4" /> Download
              </a>
            </Button>
          </>
        }
      />

      {error != null && <QueryError what="the log" error={error} />}

      <Card>
        <CardContent className="p-4 sm:p-5">
          <LogViewer text={text} live contentKey="app-log" placeholder="Nothing has been logged yet." />
        </CardContent>
      </Card>
    </div>
  );
}