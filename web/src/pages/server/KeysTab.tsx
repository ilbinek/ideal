import { useRef } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2, RefreshCw, Trash2, Upload } from "lucide-react";
import { api } from "@/lib/api";
import { QueryError } from "@/components/QueryError";
import { useConfirm } from "@/components/ui/confirm";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";

export function KeysTab({ serverId }: { serverId: number }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const keys = useQuery({
    queryKey: ["serverKeys", serverId],
    queryFn: () => api.getServerKeys(serverId),
  });
  const fileRef = useRef<HTMLInputElement>(null);

  const baseKeys = keys.data?.base ?? [];
  const modKeys = keys.data?.auto ?? [];
  const customKeys = keys.data?.custom ?? [];

  const refresh = () => queryClient.invalidateQueries({ queryKey: ["serverKeys", serverId] });
  const failed = (title: string) => (err: unknown) =>
    toast.error(title, err instanceof Error ? err.message : undefined);

  const rescan = useMutation({
    mutationFn: () => api.rescanServerKeys(serverId),
    onSuccess: () => {
      toast.success("Keys rescanned");
      refresh();
    },
    onError: failed("Rescan failed"),
  });

  const upload = useMutation({
    mutationFn: (file: File) => api.uploadServerKey(serverId, file),
    onSuccess: (_data, file) => {
      toast.success("Key uploaded", file.name);
      refresh();
    },
    onError: failed("Upload failed"),
  });

  const remove = useMutation({
    mutationFn: (key: { id: number; filename: string }) =>
      api.deleteServerKey(serverId, key.id),
    onSuccess: (_data, key) => {
      toast.success("Key deleted", key.filename);
      refresh();
    },
    onError: failed("Could not delete the key"),
  });

  if (keys.isError) {
    return (
      <QueryError
        what="keys"
        error={keys.error}
        onRetry={() => keys.refetch()}
        retrying={keys.isFetching}
      />
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm text-muted-foreground">
          Keys are rebuilt on server start, when mods are saved, after mod downloads for
          assigned mods, and when you rescan here.
        </p>
        <Button
          size="sm"
          variant="outline"
          onClick={() => rescan.mutate()}
          disabled={rescan.isPending}
        >
          {rescan.isPending ? (
            <Loader2 className="size-3.5 animate-spin" />
          ) : (
            <RefreshCw className="size-3.5" />
          )}
          Rescan keys
        </Button>
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="text-base">Base game keys</CardTitle>
            <CardDescription>From the branch install (includes a3.bikey).</CardDescription>
          </CardHeader>
          <CardContent>
            <ul className="text-sm">
              {baseKeys.map((k) => (
                <li key={k} className="text-muted-foreground">
                  {k}
                </li>
              ))}
              {!baseKeys.length && (
                <li className="text-muted-foreground">
                  None yet — install the branch and rescan, or start the server once.
                </li>
              )}
            </ul>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="text-base">Mod keys</CardTitle>
            <CardDescription>Auto-extracted from configured mods (read-only).</CardDescription>
          </CardHeader>
          <CardContent>
            <ul className="text-sm">
              {modKeys.map((k) => (
                <li key={k} className="text-muted-foreground">
                  {k}
                </li>
              ))}
              {!modKeys.length && (
                <li className="text-muted-foreground">
                  None yet — assign downloaded mods and rescan.
                </li>
              )}
            </ul>
          </CardContent>
        </Card>

        <Card className="lg:col-span-2">
          <CardHeader>
            <CardTitle className="text-base">Custom keys</CardTitle>
            <CardDescription>Always loaded in addition to base and mod keys.</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <input
              ref={fileRef}
              type="file"
              accept=".bikey"
              className="hidden"
              onChange={(e) => {
                const f = e.target.files?.[0];
                if (f) upload.mutate(f);
                e.target.value = "";
              }}
            />
            <Button
              size="sm"
              variant="outline"
              disabled={upload.isPending}
              onClick={() => fileRef.current?.click()}
            >
              {upload.isPending ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <Upload className="size-3.5" />
              )}
              Upload .bikey
            </Button>
            <ul className="text-sm">
              {customKeys.map((k) => (
                <li key={k.id} className="flex items-center justify-between gap-2">
                  <span>{k.filename}</span>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={remove.isPending}
                    title="Delete key"
                    aria-label={`Delete ${k.filename}`}
                    onClick={async () => {
                      const ok = await confirm({
                        title: `Delete ${k.filename}?`,
                        description:
                          "Clients whose mods are signed only with this key will be kicked once the server has restarted.",
                        confirmLabel: "Delete key",
                        destructive: true,
                      });
                      if (ok) remove.mutate({ id: k.id, filename: k.filename });
                    }}
                  >
                    <Trash2 className="size-3.5" />
                  </Button>
                </li>
              ))}
            </ul>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
