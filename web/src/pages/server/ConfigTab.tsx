import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { api } from "@/lib/api";
import { useConfirmDiscard, useUnsavedChanges } from "@/hooks/useUnsavedChanges";
import { QueryError } from "@/components/QueryError";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import {
  applyServerCfgForm,
  defaultServerCfgForm,
  parseServerCfgForm,
  type ServerCfgSimpleForm,
} from "@/lib/serverCfg";

type ConfigKind = "server.cfg" | "basic.cfg" | "profile";
type ServerCfgView = "simple" | "raw";

export function ConfigTab({ serverId, serverStatus }: { serverId: number; serverStatus: string }) {
  const confirmDiscard = useConfirmDiscard();
  const server = useQuery({
    queryKey: ["servers", serverId],
    queryFn: () => api.getServer(serverId),
  });
  const [kind, setKind] = useState<ConfigKind>("server.cfg");
  const [profileFile, setProfileFile] = useState<string | null>(null);

  const profileFiles = useQuery({
    queryKey: ["profileFiles", serverId, serverStatus],
    queryFn: () => api.listProfileFiles(serverId),
    enabled: kind === "profile",
  });

  useEffect(() => {
    if (kind !== "profile") return;
    if (profileFiles.data?.length && !profileFile) {
      setProfileFile(profileFiles.data[0].name);
    }
  }, [kind, profileFiles.data, profileFile]);

  // Opening another file replaces the editor, so ask first when it has edits.
  const openKind = async (next: ConfigKind) => {
    if (next === kind || !(await confirmDiscard())) return;
    setKind(next);
  };
  const openProfileFile = async (next: string) => {
    if (next === profileFile || !(await confirmDiscard())) return;
    setProfileFile(next);
  };

  const profileLabel = server.data?.profileName ?? "Server";
  const profileFolder = `profiles/home/${profileLabel}/`;
  const running = serverStatus === "running" || serverStatus === "starting";

  return (
    <Card>
      <CardHeader className="flex flex-col gap-3">
        <div className="flex flex-wrap gap-2">
          {(["server.cfg", "basic.cfg", "profile"] as const).map((k) => (
            <Button
              key={k}
              size="sm"
              variant={kind === k ? "default" : "outline"}
              onClick={() => void openKind(k)}
            >
              {k === "profile" ? "Profile" : k}
            </Button>
          ))}
        </div>
        {kind === "profile" && (
          <div className="flex flex-wrap items-center gap-3">
            <p className="text-xs text-muted-foreground">
              Profile folder: <code>{profileFolder}</code>
            </p>
            {profileFiles.isError ? (
              <QueryError
                what="the profile files"
                error={profileFiles.error}
                onRetry={() => profileFiles.refetch()}
                retrying={profileFiles.isFetching}
              />
            ) : profileFiles.data && profileFiles.data.length > 0 ? (
              <select
                className="rounded-md border border-input bg-background px-3 py-1.5 text-sm"
                value={profileFile ?? ""}
                aria-label="Profile file"
                onChange={(e) => void openProfileFile(e.target.value)}
              >
                {profileFiles.data.map((f) => (
                  <option key={f.name} value={f.name}>
                    {f.name}
                  </option>
                ))}
              </select>
            ) : profileFiles.isLoading ? (
              <Loader2 className="size-4 animate-spin text-muted-foreground" />
            ) : (
              <p className="text-xs text-muted-foreground">
                No profile files yet — start the server once to generate them.
              </p>
            )}
          </div>
        )}
      </CardHeader>
      <CardContent>
        {kind === "profile" && !profileFile ? (
          <p className="text-sm text-muted-foreground">
            No profile file selected. Run the server to create profile files in{" "}
            <code>{profileFolder}</code>.
          </p>
        ) : (
          // Keyed by the file: each file gets an editor of its own, so one
          // file's text can never be shown for, or saved over, another.
          <ConfigEditor
            key={`${kind}/${kind === "profile" ? profileFile : ""}`}
            serverId={serverId}
            kind={kind}
            profileFile={kind === "profile" ? profileFile : null}
            running={running}
          />
        )}
      </CardContent>
    </Card>
  );
}

/** Loads one config file, lets it be edited, and saves it. */
function ConfigEditor({
  serverId,
  kind,
  profileFile,
  running,
}: {
  serverId: number;
  kind: ConfigKind;
  profileFile: string | null;
  running: boolean;
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const fileName = kind === "profile" ? (profileFile ?? "") : kind;
  const queryKey = ["config", serverId, kind, profileFile];

  const cfg = useQuery({
    queryKey,
    queryFn: () =>
      kind === "profile" && profileFile
        ? api.getProfileFile(serverId, profileFile)
        : api.getServerConfig(serverId, kind),
  });

  // null until the file has loaded: there is nothing to edit, or to save, before.
  const [content, setContent] = useState<string | null>(null);
  const [form, setForm] = useState<ServerCfgSimpleForm>(defaultServerCfgForm);
  const [view, setView] = useState<ServerCfgView>("simple");
  const [dirty, setDirty] = useState(false);
  const [saveError, setSaveError] = useState("");
  useUnsavedChanges(fileName, dirty);

  // Take the file's text when it arrives, and again when a fresher copy does,
  // but never over edits in progress.
  const dirtyRef = useRef(dirty);
  dirtyRef.current = dirty;
  const loaded = cfg.data?.content;
  useEffect(() => {
    if (loaded === undefined || dirtyRef.current) return;
    setContent(loaded);
    if (kind === "server.cfg") setForm(parseServerCfgForm(loaded));
  }, [loaded, kind]);

  const simple = kind === "server.cfg" && view === "simple";

  const updateForm = <K extends keyof ServerCfgSimpleForm>(
    key: K,
    value: ServerCfgSimpleForm[K],
  ) => {
    setForm((prev) => ({ ...prev, [key]: value }));
    setDirty(true);
  };

  const switchView = (next: ServerCfgView) => {
    if (next === view || content === null) return;
    if (next === "raw") {
      setContent(applyServerCfgForm(content, form));
    } else {
      setForm(parseServerCfgForm(content));
    }
    setView(next);
  };

  const save = useMutation({
    mutationFn: async (text: string) => {
      if (kind === "profile" && profileFile) {
        await api.putProfileFile(serverId, profileFile, text);
      } else {
        await api.putServerConfig(serverId, kind, text);
      }
      return text;
    },
    onSuccess: (text) => {
      setSaveError("");
      setDirty(false);
      setContent(text);
      // What was saved is what the file holds now, also for the next visit.
      queryClient.setQueryData(queryKey, { content: text });
      toast.success(
        `${fileName} saved`,
        running ? "The server reads it the next time it starts." : undefined,
      );
    },
    onError: (err) => {
      const message = err instanceof Error ? err.message : "Failed to save";
      setSaveError(message);
      toast.error(`${fileName} was not saved`, message);
    },
  });

  if (cfg.isError) {
    return (
      <QueryError
        what={fileName}
        error={cfg.error}
        onRetry={() => cfg.refetch()}
        retrying={cfg.isFetching}
      />
    );
  }
  if (content === null) {
    return <Loader2 className="size-5 animate-spin text-muted-foreground" />;
  }

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        {kind === "server.cfg" && (
          <>
            <Button
              size="sm"
              variant={view === "simple" ? "default" : "outline"}
              onClick={() => switchView("simple")}
            >
              Simple
            </Button>
            <Button
              size="sm"
              variant={view === "raw" ? "default" : "outline"}
              onClick={() => switchView("raw")}
            >
              Raw
            </Button>
            <p className="text-xs text-muted-foreground">
              Simple edits the common settings; Raw opens the full server.cfg.
            </p>
          </>
        )}
        <div className="ml-auto flex items-center gap-2">
          <span className="text-xs text-muted-foreground">
            {save.isPending ? "Saving…" : dirty ? "Unsaved changes" : "No unsaved changes"}
          </span>
          <Button
            size="sm"
            disabled={!dirty || save.isPending}
            onClick={() => save.mutate(simple ? applyServerCfgForm(content, form) : content)}
          >
            {save.isPending && <Loader2 className="size-3.5 animate-spin" />}
            Save
          </Button>
        </div>
      </div>
      {saveError && (
        <p className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          {saveError}
        </p>
      )}
      {simple ? (
        <ServerCfgSimpleFormFields form={form} onChange={updateForm} />
      ) : (
        <textarea
          className="min-h-[400px] w-full rounded-md border border-input bg-background p-3 font-mono text-xs"
          value={content}
          aria-label={fileName}
          spellCheck={false}
          onChange={(e) => {
            setContent(e.target.value);
            setDirty(true);
          }}
        />
      )}
    </div>
  );
}
function ServerCfgSimpleFormFields({
  form,
  onChange,
}: {
  form: ServerCfgSimpleForm;
  onChange: <K extends keyof ServerCfgSimpleForm>(
    key: K,
    value: ServerCfgSimpleForm[K],
  ) => void;
}) {
  return (
    <div className="mx-auto flex max-w-xl flex-col gap-4">
      <div className="flex flex-col gap-1">
        <Label htmlFor="cfg-hostname">Server name</Label>
        <Input
          id="cfg-hostname"
          value={form.hostname}
          onChange={(e) => onChange("hostname", e.target.value)}
        />
        <p className="text-xs text-muted-foreground">Shown in the multiplayer server browser.</p>
      </div>

      <div className="flex flex-col gap-1">
        <Label htmlFor="cfg-password">Join password</Label>
        <Input
          id="cfg-password"
          type="password"
          autoComplete="new-password"
          value={form.password}
          onChange={(e) => onChange("password", e.target.value)}
          placeholder="Leave empty for a public server"
        />
        <p className="text-xs text-muted-foreground">Required for players to join. Empty = public.</p>
      </div>

      <div className="flex flex-col gap-1">
        <Label htmlFor="cfg-passwordAdmin">Admin password</Label>
        <Input
          id="cfg-passwordAdmin"
          type="password"
          autoComplete="new-password"
          value={form.passwordAdmin}
          onChange={(e) => onChange("passwordAdmin", e.target.value)}
        />
        <p className="text-xs text-muted-foreground">
          Used with <code>#login</code> in chat for admin commands.
        </p>
      </div>

      <div className="flex flex-col gap-1">
        <Label htmlFor="cfg-serverCommandPassword">Server command password</Label>
        <Input
          id="cfg-serverCommandPassword"
          type="password"
          autoComplete="new-password"
          value={form.serverCommandPassword}
          onChange={(e) => onChange("serverCommandPassword", e.target.value)}
        />
        <p className="text-xs text-muted-foreground">
          Optional password for server-side scripting commands.
        </p>
      </div>

      <div className="flex flex-col gap-1">
        <Label htmlFor="cfg-maxPlayers">Max players</Label>
        <Input
          id="cfg-maxPlayers"
          type="number"
          min={1}
          max={255}
          value={form.maxPlayers}
          onChange={(e) =>
            onChange("maxPlayers", Math.max(1, Number(e.target.value) || 1))
          }
        />
      </div>

      <div className="flex flex-col gap-1">
        <Label htmlFor="cfg-verifySignatures">Signature check</Label>
        <Select
          id="cfg-verifySignatures"
          value={String(form.verifySignatures)}
          onChange={(e) => onChange("verifySignatures", Number(e.target.value))}
        >
          <option value="0">Off — allow any mods</option>
          <option value="1">Weak — warn on mismatch</option>
          <option value="2">Full — kick unsigned / mismatched mods</option>
        </Select>
        <p className="text-xs text-muted-foreground">
          Full is recommended for public servers.
        </p>
      </div>

      <div className="flex flex-col gap-1">
        <Label htmlFor="cfg-allowedFilePatching">File patching</Label>
        <Select
          id="cfg-allowedFilePatching"
          value={String(form.allowedFilePatching)}
          onChange={(e) => onChange("allowedFilePatching", Number(e.target.value))}
        >
          <option value="0">No one</option>
          <option value="1">Headless clients only</option>
          <option value="2">Anyone</option>
        </Select>
        <p className="text-xs text-muted-foreground">
          Usually leave as &quot;No one&quot; unless you need -filePatching.
        </p>
      </div>

      <label className="flex items-start gap-2 text-sm">
        <input
          type="checkbox"
          className="mt-0.5"
          checked={form.BattlEye}
          onChange={(e) => onChange("BattlEye", e.target.checked)}
        />
        <span>
          <span className="font-medium">BattlEye</span>
          <span className="block text-xs text-muted-foreground">
            Anti-cheat. Keep enabled for public servers.
          </span>
        </span>
      </label>

      <label className="flex items-start gap-2 text-sm">
        <input
          type="checkbox"
          className="mt-0.5"
          checked={form.persistent}
          onChange={(e) => onChange("persistent", e.target.checked)}
        />
        <span>
          <span className="font-medium">Persistent</span>
          <span className="block text-xs text-muted-foreground">
            Keep the mission running when the last player leaves.
          </span>
        </span>
      </label>

      <label className="flex items-start gap-2 text-sm">
        <input
          type="checkbox"
          className="mt-0.5"
          checked={form.drawingOnMap}
          onChange={(e) => onChange("drawingOnMap", e.target.checked)}
        />
        <span>
          <span className="font-medium">Map drawing</span>
          <span className="block text-xs text-muted-foreground">
            Allow players to draw on the in-game map.
          </span>
        </span>
      </label>
    </div>
  );
}
