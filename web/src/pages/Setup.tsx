import { useState } from "react";
import { Navigate, useNavigate } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2, Package } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { CookieNotice } from "@/components/CookieNotice";

/** Shortest password the server accepts; it checks this too. */
export const MIN_PASSWORD_LENGTH = 8;

/**
 * First-run setup: the page a new install shows instead of the sign-in page,
 * until its admin password has been set here.
 */
export function Setup() {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [password, setPassword] = useState("");
  const [repeat, setRepeat] = useState("");

  const session = useQuery({ queryKey: ["session"], queryFn: () => api.session() });

  const setup = useMutation({
    mutationFn: () => api.setup(password),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["session"] });
      navigate("/", { replace: true });
    },
  });

  if (session.isLoading || !session.isFetched) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <Loader2 className="size-6 animate-spin text-muted-foreground" />
      </div>
    );
  }
  if (session.data?.authenticated) return <Navigate to="/" replace />;
  // Setup is over once a password exists, whoever set it.
  if (session.data && !session.data.setupRequired) return <Navigate to="/login" replace />;

  const tooShort = password.length > 0 && [...password].length < MIN_PASSWORD_LENGTH;
  const mismatch = repeat.length > 0 && repeat !== password;
  const ready = [...password].length >= MIN_PASSWORD_LENGTH && repeat === password;

  return (
    <div className="flex min-h-screen items-center justify-center bg-background p-4">
      <Card className="w-full max-w-md">
        <CardHeader className="items-center space-y-3 text-center">
          <div className="flex size-12 items-center justify-center rounded-md border border-border bg-secondary">
            <Package className="size-6 text-foreground" />
          </div>
          <div>
            <CardTitle className="text-2xl font-semibold tracking-tight">Welcome to IDEAL</CardTitle>
            <CardDescription className="mt-1.5">
              Set the admin password to finish the installation.
            </CardDescription>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <p className="rounded-md border border-warning/30 bg-warning/10 px-3 py-2 text-xs text-foreground">
            Until a password is set, anyone who can open this page can set it and becomes the
            admin. Do this before the port is reachable by others.
          </p>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (ready) setup.mutate();
            }}
            className="flex flex-col gap-4"
          >
            <div className="flex flex-col gap-2">
              <Label htmlFor="setup-password">Admin password</Label>
              <Input
                id="setup-password"
                type="password"
                autoFocus
                autoComplete="new-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                aria-describedby="setup-password-hint"
                className="font-mono"
              />
              <p
                id="setup-password-hint"
                className={tooShort ? "text-xs text-destructive" : "text-xs text-muted-foreground"}
              >
                At least {MIN_PASSWORD_LENGTH} characters. It signs you in with full access, so
                make it one nobody will guess.
              </p>
            </div>
            <div className="flex flex-col gap-2">
              <Label htmlFor="setup-repeat">Repeat the password</Label>
              <Input
                id="setup-repeat"
                type="password"
                autoComplete="new-password"
                value={repeat}
                onChange={(e) => setRepeat(e.target.value)}
                className="font-mono"
              />
              {mismatch && <p className="text-xs text-destructive">The two passwords differ.</p>}
            </div>
            {setup.isError && (
              <p className="text-sm text-destructive">
                {setup.error instanceof ApiError ? setup.error.message : "Could not set the password."}
              </p>
            )}
            <Button type="submit" disabled={setup.isPending || !ready} className="w-full">
              {setup.isPending && <Loader2 className="size-4 animate-spin" />}
              Set password and sign in
            </Button>
          </form>
        </CardContent>
      </Card>
      <CookieNotice />
    </div>
  );
}
