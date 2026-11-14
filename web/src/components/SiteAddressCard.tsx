import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Label } from "@/components/ui/label";
import { useToast } from "@/components/ui/toast";

const MAX_ADDRESSES = 5;

function parseAddresses(text: string): string[] {
  return text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
}

/**
 * The addresses this installation is reached under. Steam sign-in is only offered and
 * accepted for these. Saves separately from the rest of the Settings page.
 */
export function SiteAddressCard() {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { data, isError } = useQuery({
    queryKey: ["settings", "site"],
    queryFn: () => api.getSiteSettings(),
  });

  const [text, setText] = useState("");
  // Nothing is saved until the stored list has arrived, so an empty box can
  // never overwrite addresses that simply have not loaded yet.
  const [loaded, setLoaded] = useState(false);

  useEffect(() => {
    if (data) {
      setText(data.siteUrls.join("\n"));
      setLoaded(true);
    }
  }, [data]);

  const save = useMutation({
    mutationFn: () => api.saveSiteSettings({ siteUrls: parseAddresses(text) }),
    onSuccess: (saved) => {
      toast.success("Site address saved");
      queryClient.setQueryData(["settings", "site"], saved);
      queryClient.invalidateQueries({ queryKey: ["session"] });
    },
    onError: (e) =>
      toast.error("Failed to save", e instanceof ApiError ? e.message : undefined),
  });

  const here = window.location.origin;
  const addresses = parseAddresses(text);
  const hasHere = addresses.some((a) => a.replace(/\/+$/, "").toLowerCase() === here.toLowerCase());
  const stored = data?.siteUrls ?? [];

  return (
    <Card className="max-w-xl">
      <CardHeader>
        <CardTitle className="text-base">Site address</CardTitle>
        <CardDescription>
          The address people open this site at, for example https://ideal.example.com. Steam
          sign-in only works at the addresses listed here, because the answer from Steam is
          checked against them.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4 text-sm">
        {loaded && stored.length === 0 && (
          <p className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs">
            No site address is set, so Steam sign-in is switched off. Only the admin password
            works until one is saved.
          </p>
        )}
        {isError && (
          <p className="text-xs text-destructive">Could not load the site addresses.</p>
        )}
        <div className="flex flex-col gap-1">
          <Label htmlFor="site-addresses">Addresses, one per line</Label>
          <textarea
            id="site-addresses"
            className="min-h-[96px] rounded-md border border-input bg-background px-3 py-2 font-mono text-xs"
            value={text}
            disabled={!loaded}
            onChange={(e) => setText(e.target.value)}
            placeholder={here}
            spellCheck={false}
          />
          <p className="text-xs text-muted-foreground">
            Up to {MAX_ADDRESSES}. Add one for each way the site is reached, such as a public
            name and a LAN address. Use https:// where the site is served over HTTPS.
          </p>
        </div>
        {loaded && !hasHere && (
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <span className="text-muted-foreground">
              You are here at <span className="font-mono">{here}</span>.
            </span>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={addresses.length >= MAX_ADDRESSES}
              onClick={() => setText([...addresses, here].join("\n"))}
            >
              Add this address
            </Button>
          </div>
        )}
        <div>
          <Button size="sm" onClick={() => save.mutate()} disabled={!loaded || save.isPending}>
            {save.isPending && <Loader2 className="size-3.5 animate-spin" />}
            Save site address
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}
