import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Loader2, Plus, RotateCw, Trash2 } from "lucide-react";
import { Link } from "react-router-dom";
import { api } from "@/lib/api";
import { formatSize } from "@/lib/utils";
import { useBranchInstall } from "@/hooks/useServerLogs";
import { permissionsOf, useSession } from "@/hooks/useSession";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/ui/confirm";
import { QueryError } from "@/components/QueryError";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useState } from "react";
import * as React from "react";
import { PageHeader } from "@/components/PageHeader";

export function Branches() {
  const queryClient = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const installSnap = useBranchInstall();
  // Someone who manages branches and nothing else has no Servers page to go back to.
  const perms = permissionsOf(useSession().data);
  const [newName, setNewName] = useState("");
  const [newSteamBranch, setNewSteamBranch] = useState("");

  const branches = useQuery({
    queryKey: ["branches"],
    queryFn: () => api.getBranches(),
  });

  const failed = (title: string) => (err: unknown) =>
    toast.error(title, err instanceof Error ? err.message : undefined);

  const install = useMutation({
    mutationFn: (id: number) => api.installBranch(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["branches"] }),
    onError: failed("Could not start the install"),
  });

  // Refresh on success; toast when async install fails (e.g. Steam not logged in)
  const prevInstalling = React.useRef(installSnap.installing);
  React.useEffect(() => {
    if (prevInstalling.current && !installSnap.installing) {
      if (installSnap.error) {
        toast.error("Branch install failed", installSnap.error);
      } else {
        queryClient.invalidateQueries({ queryKey: ["branches"] });
      }
    }
    prevInstalling.current = installSnap.installing;
  }, [installSnap.installing, installSnap.error, queryClient, toast]);

  const create = useMutation({
    mutationFn: () => api.createBranch(newName, newSteamBranch),
    onSuccess: () => {
      toast.success("Branch added", newName);
      setNewName("");
      setNewSteamBranch("");
      queryClient.invalidateQueries({ queryKey: ["branches"] });
    },
    onError: failed("Could not add the branch"),
  });

  const remove = useMutation({
    mutationFn: (branch: { id: number; name: string }) => api.deleteBranch(branch.id),
    onSuccess: (_data, branch) => {
      toast.success("Branch deleted", branch.name);
      queryClient.invalidateQueries({ queryKey: ["branches"] });
    },
    onError: failed("Could not delete the branch"),
  });

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title="Branches"
        description="Central Arma 3 dedicated server installs (built-in downloader by default; override in Settings). Soft versioning keeps running servers on their current branch files while updates install into a new generation."
        actions={
          perms.canAccessServers ? (
            <Button variant="outline" asChild>
              <Link to="/servers">Back to servers</Link>
            </Button>
          ) : undefined
        }
      />

      {(installSnap.installing || !!installSnap.error) && (
        <Card>
          <CardContent className="flex flex-col gap-2 pt-6">
            {installSnap.message && installSnap.message !== installSnap.error && (
              <p className="text-sm">{installSnap.message}</p>
            )}
            {installSnap.installing && <Progress value={installSnap.percentage} />}
            {installSnap.error && (
              <p className="text-sm text-destructive">{installSnap.error}</p>
            )}
          </CardContent>
        </Card>
      )}

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Installed branches</CardTitle>
        </CardHeader>
        <CardContent>
          {branches.isLoading ? (
            <Loader2 className="size-5 animate-spin" />
          ) : branches.isError ? (
            <QueryError
              what="branches"
              error={branches.error}
              onRetry={() => branches.refetch()}
              retrying={branches.isFetching}
            />
          ) : !branches.data?.length ? (
            <p className="text-sm text-muted-foreground">
              No branches yet. Add one below, then install it.
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Name</TableHead>
                  <TableHead>Steam branch</TableHead>
                  <TableHead>Install path</TableHead>
                  <TableHead>Size</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead className="text-right">Actions</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {branches.data?.map((b) => (
                  <TableRow key={b.id}>
                    <TableCell className="font-medium">{b.name}</TableCell>
                    <TableCell className="text-muted-foreground">
                      {b.steamBranch || "(default)"}
                    </TableCell>
                    <TableCell className="max-w-[200px] truncate text-xs text-muted-foreground" title={b.installPath}>
                      {b.installPath}
                    </TableCell>
                    <TableCell className="whitespace-nowrap tabular-nums text-muted-foreground">
                      {b.installed && b.sizeBytes > 0 ? formatSize(b.sizeBytes) : "—"}
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-wrap gap-1.5">
                        <Badge variant={b.installed ? "default" : "outline"}>
                          {b.installed ? "installed" : "not installed"}
                        </Badge>
                        {b.updateAvailable && (
                          <Badge variant="destructive">update available</Badge>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="text-right">
                      <div className="flex justify-end gap-2">
                        <Button
                          size="sm"
                          variant={b.installed && !b.updateAvailable ? "outline" : "default"}
                          disabled={install.isPending || installSnap.installing}
                          onClick={() => install.mutate(b.id)}
                        >
                          {b.installed ? (
                            <RotateCw className="size-3.5" />
                          ) : (
                            <Download className="size-3.5" />
                          )}
                          {!b.installed
                            ? "Install"
                            : b.updateAvailable
                              ? "Update"
                              : "Redownload"}
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={remove.isPending}
                          title="Delete branch"
                          aria-label={`Delete branch ${b.name}`}
                          onClick={async () => {
                            const ok = await confirm({
                              title: `Delete branch "${b.name}"?`,
                              description: (
                                <>
                                  This removes the branch from Ideal and deletes its files at{" "}
                                  <span className="font-mono text-xs">{b.installPath}</span>.
                                </>
                              ),
                              confirmLabel: "Delete branch",
                              destructive: true,
                            });
                            if (ok) remove.mutate({ id: b.id, name: b.name });
                          }}
                        >
                          <Trash2 className="size-3.5" />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Add branch</CardTitle>
          <CardDescription>
            Steam beta name (e.g. profiling, creatordlc). Leave empty for main.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4 sm:flex-row sm:items-end">
          <div className="flex flex-1 flex-col gap-2">
            <Label>Display name</Label>
            <Input value={newName} onChange={(e) => setNewName(e.target.value)} />
          </div>
          <div className="flex flex-1 flex-col gap-2">
            <Label>Steam branch</Label>
            <Input
              value={newSteamBranch}
              onChange={(e) => setNewSteamBranch(e.target.value)}
              placeholder="optional"
            />
          </div>
          <Button disabled={!newName || create.isPending} onClick={() => create.mutate()}>
            <Plus className="size-4" /> Add
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
