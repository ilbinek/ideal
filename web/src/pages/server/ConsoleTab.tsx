import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Loader2, Play } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { ServerStatusSnapshot, SqfResult } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

/** One run from this visit: what was sent and what came of it. */
interface Run {
  id: number;
  at: Date;
  code: string;
  result?: SqfResult;
  error?: string;
}

/** Why code cannot be run right now, or null when it can. */
function notNow(live?: ServerStatusSnapshot): string | null {
  if (!live || (live.status !== "running" && live.status !== "starting")) {
    return "The server is not running.";
  }
  const agent = live.agent;
  if (!agent) return "Waiting for the server's status.";
  switch (agent.state) {
    case "off":
    case "unavailable":
      return (agent.reason ?? "The server add-on is not in use on this server.") + " The console works through it.";
    case "waiting":
      return "The server's add-on has not reported in yet.";
    case "connected":
      return "No mission is running. The add-on takes code from inside a running mission.";
    case "frozen":
      return "The server's game loop is frozen, so nothing would run the code.";
    default:
      return null;
  }
}

function Outcome({ run }: { run: Run }) {
  if (run.error) {
    return <p className="text-destructive">{run.error}</p>;
  }
  if (!run.result) {
    return <Loader2 className="size-4 animate-spin text-muted-foreground" />;
  }
  if (run.result.nothing) {
    return (
      <p className="text-muted-foreground">
        No value came back. That is normal for code that only does something. A script error
        ends the same way: the game writes those to the server's RPT, on the Logs tab.
      </p>
    );
  }
  return (
    <>
      <pre className="max-h-64 overflow-auto rounded-md bg-muted/40 p-2 font-mono text-xs break-all whitespace-pre-wrap">
        {run.result.text}
      </pre>
      {run.result.cut && (
        <p className="text-xs text-muted-foreground">
          This is the first 8,000 characters of the result; the rest was cut.
        </p>
      )}
    </>
  );
}

/**
 * Runs SQF on the running server, for full admins. Whoever can use this can
 * do on the server whatever a script can, so every run is written into the
 * server's History before it is sent.
 */
export function ConsoleTab({ serverId, live }: { serverId: number; live?: ServerStatusSnapshot }) {
  const queryClient = useQueryClient();
  const [code, setCode] = useState("");
  const [runs, setRuns] = useState<Run[]>([]);

  const settle = (id: number, change: Partial<Run>) =>
    setRuns((all) => all.map((r) => (r.id === id ? { ...r, ...change } : r)));

  const run = useMutation({
    mutationFn: (req: { id: number; code: string }) => api.agentSqf(serverId, req.code),
    onMutate: (req) => {
      setRuns((all) => [{ id: req.id, at: new Date(), code: req.code }, ...all].slice(0, 30));
    },
    onSuccess: (result, req) => settle(req.id, { result }),
    onError: (e, req) =>
      settle(req.id, {
        error: e instanceof ApiError ? e.message : "The code could not be sent.",
      }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["servers", serverId, "events"] }),
  });

  const why = notNow(live);
  const canRun = !why && !run.isPending && code.trim() !== "";
  const submit = () => {
    if (canRun) run.mutate({ id: Date.now(), code });
  };

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader>
          <CardTitle className="text-base">Console</CardTitle>
          <CardDescription>
            Runs SQF on the server, inside the running mission, and shows what it returns. Only
            full admins see this tab. Every run goes into the server's History, with your name
            and the code, before it is sent.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3 text-sm">
          <textarea
            className="min-h-40 w-full rounded-md border border-input bg-background p-3 font-mono text-xs"
            value={code}
            aria-label="SQF code to run on the server"
            placeholder={'count allPlayers'}
            spellCheck={false}
            onChange={(e) => setCode(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
                e.preventDefault();
                submit();
              }
            }}
          />
          <div className="flex flex-wrap items-center gap-3">
            <Button type="button" disabled={!canRun} onClick={submit}>
              {run.isPending ? <Loader2 className="animate-spin" /> : <Play />}
              Run on the server
            </Button>
            <span className="text-xs text-muted-foreground">Ctrl+Enter runs it too.</span>
            {why && <span className="text-xs text-muted-foreground">{why}</span>}
          </div>
          <ul className="list-disc space-y-1 pl-5 text-xs text-muted-foreground">
            <li>
              The code runs on the server only, in one go inside a frame of the game. It cannot
              wait: <code>sleep</code> and <code>waitUntil</code> need{" "}
              <code>[] spawn {"{ … }"}</code> around them. A long loop stalls the server for as
              long as it runs.
            </li>
            <li>
              Write no <code>//</code> comments: the game does not understand them in code it is
              handed this way.
            </li>
            <li>
              The value of the last statement comes back as text, up to 8,000 characters. Ideal
              waits 10 seconds for it.
            </li>
            <li>Up to 16 KB of code.</li>
          </ul>
        </CardContent>
      </Card>

      {runs.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">This visit's runs</CardTitle>
            <CardDescription>
              Newest first. They are gone when you leave the page; the server's History on the
              Automation tab keeps what was run and by whom.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <ul className="flex flex-col divide-y divide-border text-sm">
              {runs.map((r) => (
                <li key={r.id} className="flex flex-col gap-2 py-3 first:pt-0 last:pb-0">
                  <div className="flex items-baseline gap-3">
                    <span className="font-mono text-xs text-muted-foreground">
                      {r.at.toLocaleTimeString()}
                    </span>
                    <button
                      type="button"
                      className="text-xs underline text-muted-foreground hover:text-foreground"
                      onClick={() => setCode(r.code)}
                    >
                      Put back into the editor
                    </button>
                  </div>
                  <pre className="max-h-40 overflow-auto font-mono text-xs whitespace-pre-wrap text-muted-foreground">
                    {r.code}
                  </pre>
                  <Outcome run={r} />
                </li>
              ))}
            </ul>
          </CardContent>
        </Card>
      )}
    </div>
  );
}
