import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ExternalLink, Loader2, RefreshCw } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { AppUpdateStatus } from "@/lib/types";
import { formatDate } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";

function latestText(status: AppUpdateStatus): string {
  if (!status.isRelease) return "Not checked";
  if (status.latestVersion) return status.latestVersion;
  return status.checkedAt ? "No release found" : "Not checked yet";
}

/**
 * Ideal's own version and the check for newer releases on GitHub. This is about Ideal
 * itself; mod and server branch updates are the "Update notifications" card.
 */
export function AppUpdateCard() {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { data, isError } = useQuery({
    queryKey: ["app-update"],
    queryFn: () => api.getAppUpdate(),
  });

  const setEnabled = useMutation({
    mutationFn: (checkEnabled: boolean) => api.saveAppUpdateSettings({ checkEnabled }),
    onSuccess: (status) => {
      queryClient.setQueryData(["app-update"], status);
      toast.success(status.checkEnabled ? "Release check switched on" : "Release check switched off");
    },
    onError: (e) =>
      toast.error("Failed to save", e instanceof ApiError ? e.message : undefined),
  });

  const checkNow = useMutation({
    mutationFn: () => api.checkAppUpdateNow(),
    onSuccess: (status) => {
      queryClient.setQueryData(["app-update"], status);
      if (status.error) {
        toast.error("Check failed", status.error);
      } else if (status.updateAvailable) {
        toast.success(`Ideal ${status.latestVersion} is available`);
      } else {
        toast.success("Ideal is up to date");
      }
    },
    onError: (e) =>
      toast.error("Check failed", e instanceof ApiError ? e.message : undefined),
  });

  return (
    <Card className="max-w-xl">
      <CardHeader>
        <CardTitle className="text-base">Ideal updates</CardTitle>
        <CardDescription>
          The version of Ideal that is running, and whether a newer release has been published
          on GitHub. Ideal does not update itself; a new release is installed by hand.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4 text-sm">
        {isError && <p className="text-xs text-destructive">Could not load the version.</p>}
        {data && (
          <>
            <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5">
              <dt className="text-muted-foreground">Running</dt>
              <dd className="font-mono text-xs leading-5">{data.currentVersion}</dd>
              <dt className="text-muted-foreground">Latest release</dt>
              <dd className="flex flex-wrap items-center gap-x-2 text-xs leading-5">
                <span className={data.latestVersion ? "font-mono" : "text-muted-foreground"}>
                  {latestText(data)}
                </span>
                {data.latestVersion && !data.updateAvailable && (
                  <span className="text-success">Up to date</span>
                )}
                {data.updateAvailable && data.releaseUrl.startsWith("https://github.com/") && (
                  <a
                    href={data.releaseUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex items-center gap-1 text-info underline-offset-4 hover:underline"
                  >
                    View release
                    <ExternalLink className="size-3" />
                  </a>
                )}
              </dd>
              <dt className="text-muted-foreground">Last checked</dt>
              <dd className="text-xs leading-5 text-muted-foreground">
                {data.checkedAt ? formatDate(data.checkedAt) : "Never"}
              </dd>
            </dl>

            {!data.isRelease && (
              <p className="rounded-md border border-border bg-secondary/50 px-3 py-2 text-xs text-muted-foreground">
                This build was not made from a release tag, so it has no version to compare
                and does not check for releases.
              </p>
            )}
            {data.error && (
              <p className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs">
                The last check failed: {data.error}
              </p>
            )}

            <label className="flex items-start gap-2">
              <input
                type="checkbox"
                className="mt-1"
                checked={data.checkEnabled}
                disabled={setEnabled.isPending}
                onChange={(e) => setEnabled.mutate(e.target.checked)}
              />
              <span>
                <span className="font-medium">Check for new releases</span>
                <span className="mt-1 block text-xs text-muted-foreground">
                  Ideal asks GitHub shortly after it starts and then every 6 hours, and shows a
                  banner to full admins when a newer release is out. The request carries the
                  running version and nothing else about this installation.
                </span>
              </span>
            </label>

            <div>
              <Button
                size="sm"
                variant="outline"
                onClick={() => checkNow.mutate()}
                disabled={!data.isRelease || checkNow.isPending}
              >
                {checkNow.isPending ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <RefreshCw className="size-3.5" />
                )}
                Check now
              </Button>
            </div>
          </>
        )}
      </CardContent>
    </Card>
  );
}
