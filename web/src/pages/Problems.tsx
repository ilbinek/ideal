import { createContext, useContext, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  ArrowRight,
  Check,
  CheckCheck,
  CheckCircle2,
  KeyRound,
  Loader2,
  X,
  XCircle,
} from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { cn, formatDate } from "@/lib/utils";
import { useProblems } from "@/hooks/useProblems";
import { ExitSummaryDetails } from "@/components/ExitSummaryDetails";
import { PageHeader } from "@/components/PageHeader";
import { QueryError } from "@/components/QueryError";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import type { Problem } from "@/lib/types";

/** Kinds that describe a lasting state: they close by themselves once it ends. */
const CONDITIONS = new Set(["steam_login", "low_disk", "server_frozen", "agent_missing", "weak_admin_password"]);

function when(unixSeconds: number): string {
  return unixSeconds > 0 ? formatDate(new Date(unixSeconds * 1000).toISOString()) : "—";
}

/** Where to go to deal with a problem. */
function subjectLink(p: Problem): { to: string; label: string } | null {
  switch (p.subjectType) {
    case "server":
      return { to: `/servers/${p.subjectId}`, label: "Open server" };
    case "mod":
      return { to: `/mods/${p.subjectId}`, label: "Open mod" };
    case "downloads":
      return { to: "/mods", label: "Open mods" };
    case "branch":
      return { to: "/branches", label: "Open branches" };
    case "steam":
    case "host":
      return { to: "/settings", label: "Open Settings" };
    default:
      return null;
  }
}

/** A new admin password that was just generated, to be shown once. */
interface NewAdminPassword {
  serverName: string;
  password: string;
  restartNeeded: boolean;
}

/**
 * Where a generated password is handed for showing. The dialog belongs to the
 * page and not to the problem's card: generating the password resolves the
 * problem, and the card goes away with it.
 */
const ShowNewPassword = createContext<(result: NewAdminPassword) => void>(() => {});

/**
 * The fix for a server that still has the admin password every old install
 * shared: a new random one, written to its config and shown once.
 */
function NewAdminPasswordButton({ serverId, serverName }: { serverId: number; serverName: string }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const show = useContext(ShowNewPassword);
  const generate = useMutation({
    mutationFn: () => api.generateAdminPassword(serverId),
    onSuccess: (res) => {
      show({ serverName, ...res });
      queryClient.invalidateQueries({ queryKey: ["problems"] });
      queryClient.invalidateQueries({ queryKey: ["serverConfig", serverId] });
    },
    onError: (e) =>
      toast.error("The password was not changed", e instanceof ApiError ? e.message : undefined),
  });
  return (
    <Button size="sm" disabled={generate.isPending} onClick={() => generate.mutate()}>
      {generate.isPending ? <Loader2 className="size-3.5 animate-spin" /> : <KeyRound className="size-3.5" />}
      Generate a new one
    </Button>
  );
}

function NewAdminPasswordDialog({
  result,
  onClose,
}: {
  result: NewAdminPassword | null;
  onClose: () => void;
}) {
  return (
    <Dialog open={!!result} onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New admin password for {result?.serverName}</DialogTitle>
          <DialogDescription>
            It has been written to the server's server.cfg as passwordAdmin. You can read it there
            at any time, on the server's Config tab.
          </DialogDescription>
        </DialogHeader>
        <p className="select-all rounded-md border border-border bg-muted px-3 py-2 font-mono text-sm">
          {result?.password}
        </p>
        {result?.restartNeeded && (
          <p className="text-sm text-muted-foreground">
            The server is running and reads its config only when it starts: until its next restart
            the old password still works.
          </p>
        )}
        <DialogFooter>
          <DialogClose asChild>
            <Button>Done</Button>
          </DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ProblemCard({
  problem,
  busy,
  onAck,
  onDismiss,
}: {
  problem: Problem;
  busy: boolean;
  onAck: () => void;
  onDismiss: () => void;
}) {
  const resolved = problem.resolvedAt > 0;
  const seen = problem.ackedAt > 0;
  const warning = problem.severity === "warning";
  const condition = CONDITIONS.has(problem.kind);
  const link = subjectLink(problem);
  const Icon = resolved ? CheckCircle2 : warning ? AlertTriangle : XCircle;

  return (
    <Card className={cn(resolved && "opacity-70")}>
      <CardContent className="flex flex-col gap-3 p-4 sm:flex-row sm:items-start sm:p-5">
        <Icon
          className={cn(
            "mt-0.5 size-5 shrink-0",
            resolved ? "text-muted-foreground" : warning ? "text-warning" : "text-destructive",
          )}
        />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-sm font-semibold">{problem.title}</h2>
            {problem.subjectName && (
              <span className="truncate text-sm text-muted-foreground">{problem.subjectName}</span>
            )}
            {problem.count > 1 && (
              <Badge variant="outline" title="How many times this has happened since it was opened">
                {problem.count} times
              </Badge>
            )}
            {!resolved && seen && (
              <Badge variant="secondary" title={`Acknowledged by ${problem.ackedBy || "someone"}`}>
                seen
              </Badge>
            )}
            {resolved && <Badge variant="outline">resolved</Badge>}
          </div>
          {problem.detail && (
            <p className="mt-1.5 whitespace-pre-wrap break-words text-sm text-muted-foreground">
              {problem.detail}
            </p>
          )}
          {problem.kind === "crash" && (
            <ExitSummaryDetails data={problem.data} className="mt-2" />
          )}
          <p className="mt-2 text-xs text-muted-foreground">
            {problem.count > 1
              ? `First ${when(problem.firstAt)} · last ${when(problem.lastAt)}`
              : when(problem.lastAt)}
            {resolved &&
              ` · ${
                problem.resolvedBy === "system"
                  ? "went away by itself"
                  : `dismissed by ${problem.resolvedBy || "someone"}`
              } ${when(problem.resolvedAt)}`}
            {!resolved && condition && " · closes by itself once it is fixed"}
          </p>
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {link && (
            <Button asChild size="sm" variant="outline">
              <Link to={link.to}>
                {link.label} <ArrowRight className="size-3.5" />
              </Link>
            </Button>
          )}
          {!resolved && problem.kind === "weak_admin_password" && (
            <NewAdminPasswordButton serverId={problem.subjectId} serverName={problem.subjectName} />
          )}
          {!resolved && !seen && (
            <Button
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={onAck}
              title="Mark as seen. It stays here until it is resolved."
            >
              <Check className="size-3.5" /> Acknowledge
            </Button>
          )}
          {!resolved && !condition && (
            <Button size="sm" variant="ghost" disabled={busy} onClick={onDismiss} title="Remove from the inbox">
              <X className="size-3.5" /> Dismiss
            </Button>
          )}
        </div>
      </CardContent>
    </Card>
  );
}

export function Problems() {
  const toast = useToast();
  const queryClient = useQueryClient();
  const live = useProblems();
  const [showHistory, setShowHistory] = useState(false);
  const [newPassword, setNewPassword] = useState<NewAdminPassword | null>(null);

  const history = useQuery({
    queryKey: ["problems", "all"],
    queryFn: () => api.getProblems(true),
    enabled: showHistory,
  });

  // The live list changed, so the history is out of date too.
  useEffect(() => {
    if (showHistory) queryClient.invalidateQueries({ queryKey: ["problems", "all"] });
  }, [live, showHistory, queryClient]);

  const failed = (title: string) => (err: unknown) =>
    toast.error(title, err instanceof Error ? err.message : undefined);

  const ack = useMutation({
    mutationFn: (id: number) => api.ackProblem(id),
    onError: failed("Could not acknowledge the problem"),
  });
  const dismiss = useMutation({
    mutationFn: (id: number) => api.dismissProblem(id),
    onError: failed("Could not dismiss the problem"),
  });
  const ackAll = useMutation({
    mutationFn: () => api.ackAllProblems(),
    onError: failed("Could not acknowledge the problems"),
  });
  const busy = ack.isPending || dismiss.isPending || ackAll.isPending;

  const resolved = showHistory
    ? (history.data?.problems ?? []).filter((p) => p.resolvedAt > 0)
    : [];

  return (
    <ShowNewPassword.Provider value={setNewPassword}>
    <div className="flex flex-col gap-6">
      <NewAdminPasswordDialog result={newPassword} onClose={() => setNewPassword(null)} />
      <PageHeader
        title="Problems"
        description="What went wrong and still needs attention: failed downloads and installs, servers that would not start or exited, a Steam login that expired, a disk running full. New problems are also sent to Discord when a webhook is set."
        actions={
          <>
            <Button variant="outline" onClick={() => setShowHistory((v) => !v)}>
              {showHistory ? "Hide resolved" : "Show resolved"}
            </Button>
            <Button
              variant="outline"
              disabled={live.unseen === 0 || busy}
              onClick={() => ackAll.mutate()}
            >
              {ackAll.isPending ? (
                <Loader2 className="size-4 animate-spin" />
              ) : (
                <CheckCheck className="size-4" />
              )}
              Acknowledge all
            </Button>
          </>
        }
      />

      {live.problems.length === 0 ? (
        <Card className="border-dashed">
          <CardContent className="flex items-center gap-3 p-5 text-sm">
            <CheckCircle2 className="size-5 shrink-0 text-success" />
            <div>
              <p className="font-medium">Nothing needs attention.</p>
              <p className="text-muted-foreground">Problems show up here as they happen.</p>
            </div>
          </CardContent>
        </Card>
      ) : (
        <div className="flex flex-col gap-2">
          {live.problems.map((p) => (
            <ProblemCard
              key={p.id}
              problem={p}
              busy={busy}
              onAck={() => ack.mutate(p.id)}
              onDismiss={() => dismiss.mutate(p.id)}
            />
          ))}
        </div>
      )}

      {showHistory && (
        <div className="flex flex-col gap-2">
          <h2 className="text-sm font-medium text-muted-foreground">
            Resolved in the last 30 days
          </h2>
          {history.isLoading ? (
            <Loader2 className="size-5 animate-spin text-muted-foreground" />
          ) : history.isError ? (
            <QueryError
              what="resolved problems"
              error={history.error}
              onRetry={() => history.refetch()}
              retrying={history.isFetching}
            />
          ) : resolved.length === 0 ? (
            <p className="text-sm text-muted-foreground">Nothing has been resolved yet.</p>
          ) : (
            resolved.map((p) => (
              <ProblemCard key={p.id} problem={p} busy onAck={() => {}} onDismiss={() => {}} />
            ))
          )}
        </div>
      )}
    </div>
    </ShowNewPassword.Provider>
  );
}
