import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowUpCircle, ExternalLink, X } from "lucide-react";
import { api } from "@/lib/api";
import { Button } from "@/components/ui/button";

/** Holds the release version the banner was last closed for, in this browser. */
const STORAGE_KEY = "ideal_update_dismissed_version";

function readDismissed(): string {
  try {
    return localStorage.getItem(STORAGE_KEY) ?? "";
  } catch {
    return "";
  }
}

/**
 * Tells full admins that a newer Ideal release is out. Closing it hides it for that
 * release only, so the next release shows it again.
 */
export function UpdateBanner({ enabled }: { enabled: boolean }) {
  const { data } = useQuery({
    queryKey: ["app-update"],
    queryFn: () => api.getAppUpdate(),
    enabled,
    staleTime: 5 * 60 * 1000,
    refetchInterval: 30 * 60 * 1000,
  });
  const [dismissed, setDismissed] = useState(readDismissed);

  if (!enabled || !data || !data.checkEnabled || !data.updateAvailable) return null;
  if (data.latestVersion === dismissed) return null;

  const dismiss = () => {
    try {
      localStorage.setItem(STORAGE_KEY, data.latestVersion);
    } catch {
      /* without storage it is hidden until the page is reloaded */
    }
    setDismissed(data.latestVersion);
  };

  return (
    <div role="status" className="border-b border-info/25 bg-info/10 px-4 py-2 sm:px-6">
      <div className="mx-auto flex w-full max-w-7xl items-center gap-3">
        <ArrowUpCircle className="size-4 shrink-0 text-info" />
        <p className="min-w-0 flex-1 text-sm">
          <span className="font-medium">Ideal {data.latestVersion} is available.</span>{" "}
          <span className="text-muted-foreground">You have {data.currentVersion}.</span>
        </p>
        {data.releaseUrl.startsWith("https://github.com/") && (
          <Button asChild size="sm" variant="outline" className="shrink-0">
            <a href={data.releaseUrl} target="_blank" rel="noopener noreferrer">
              View release
              <ExternalLink className="size-3.5" />
            </a>
          </Button>
        )}
        <button
          type="button"
          className="shrink-0 rounded-md p-1.5 text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground"
          onClick={dismiss}
          title="Hide until the next release"
          aria-label="Hide until the next release"
        >
          <X className="size-4" />
        </button>
      </div>
    </div>
  );
}
