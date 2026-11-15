import { useEffect, useState } from "react";
import { Navigate, useNavigate, useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2, Package } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { CookieNotice } from "@/components/CookieNotice";

export function Login() {
  const [password, setPassword] = useState("");
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [searchParams] = useSearchParams();
  const steamError = searchParams.get("error");

  const session = useQuery({
    queryKey: ["session"],
    queryFn: () => api.session(),
  });

  useEffect(() => {
    if (session.data?.authenticated) {
      navigate("/", { replace: true });
    }
  }, [session.data?.authenticated, navigate]);

  const login = useMutation({
    mutationFn: () => api.login(password),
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

  // A new install has no password to sign in with yet.
  if (session.data?.setupRequired) return <Navigate to="/setup" replace />;

  const steamErrorMessage =
    steamError === "steam_cancelled"
      ? "Steam sign-in was cancelled."
      : steamError === "steam_unauthorized"
        ? "Your Steam account is not authorized. Ask an admin to add you."
        : steamError === "steam_not_configured"
          ? "Steam sign-in is not set up yet. An admin has to sign in with the password and set the site address in Settings."
          : steamError === "steam_wrong_address"
            ? "Steam sign-in is not available at this address. Open the site at the address your admin gave you."
            : steamError
              ? "Steam sign-in failed. Try again."
              : null;
  // Unknown (older server) counts as available.
  const steamAvailable = session.data?.steamLoginEnabled !== false;

  return (
    <div className="flex min-h-screen items-center justify-center bg-background p-4">
      <Card className="w-full max-w-sm">
        <CardHeader className="items-center space-y-3 text-center">
          <div className="flex size-12 items-center justify-center rounded-md border border-border bg-secondary">
            <Package className="size-6 text-foreground" />
          </div>
          <div>
            <CardTitle className="text-2xl font-semibold tracking-tight">IDEAL</CardTitle>
            <CardDescription className="mt-1.5">Arma 3 Mod Manager</CardDescription>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              login.mutate();
            }}
            className="flex flex-col gap-4"
          >
            <div className="flex flex-col gap-2">
              <Label htmlFor="password">Admin password</Label>
              <Input
                id="password"
                type="password"
                autoFocus
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="Enter password"
                className="font-mono"
              />
            </div>
            {login.isError && (
              <p className="text-sm text-destructive">
                {login.error instanceof ApiError
                  ? login.error.message
                  : "Login failed"}
              </p>
            )}
            <Button type="submit" disabled={login.isPending || !password} className="w-full">
              {login.isPending && <Loader2 className="size-4 animate-spin" />}
              Sign in
            </Button>
          </form>

          <div className="relative flex items-center gap-3">
            <div className="h-px flex-1 bg-border" />
            <span className="text-xs text-muted-foreground">or</span>
            <div className="h-px flex-1 bg-border" />
          </div>
          {steamErrorMessage && (
            <p className="text-sm text-destructive">{steamErrorMessage}</p>
          )}
          {steamAvailable ? (
            <Button type="button" variant="outline" className="w-full" asChild>
              <a href="/api/auth/steam">
                <SteamIcon className="size-4" />
                Sign in through Steam
              </a>
            </Button>
          ) : (
            <>
              <Button type="button" variant="outline" className="w-full" disabled>
                <SteamIcon className="size-4" />
                Sign in through Steam
              </Button>
              <p className="text-xs text-muted-foreground">
                Steam sign-in is off until an admin signs in with the password and sets the
                site address in Settings.
              </p>
            </>
          )}
        </CardContent>
      </Card>
      <CookieNotice />
    </div>
  );
}

function SteamIcon({ className }: { className?: string }) {
  return (
    <svg className={className} viewBox="0 0 24 24" fill="currentColor" aria-hidden>
      <path d="M12 2a10 10 0 0 0-10 9.37l5.4 2.23a2.7 2.7 0 0 1 1.52-.46c.14 0 .27.01.4.03l2.4-3.47v-.05a3.43 3.43 0 1 1 3.43 3.43h-.07l-3.42 2.44c0 .11.02.22.02.34a2.71 2.71 0 0 1-2.71 2.71 2.72 2.72 0 0 1-2.66-2.18L2.3 14.4A10 10 0 1 0 12 2zm-3.84 14.37-2.18-.9a2.72 2.72 0 0 0 5.2.76l.02-.1-2.45-1.01a1.9 1.9 0 0 1-.59.25zm9.7-7.2a2.4 2.4 0 1 0-2.4 2.4 2.4 2.4 0 0 0 2.4-2.4zm-4.14 0a1.74 1.74 0 1 1 1.74 1.74 1.74 1.74 0 0 1-1.74-1.74z" />
    </svg>
  );
}
