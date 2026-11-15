import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { MIN_PASSWORD_LENGTH } from "@/pages/Setup";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useToast } from "@/components/ui/toast";

/** Changes the password that signs in as the admin. Saves on its own. */
export function AdminPasswordCard() {
  const toast = useToast();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [repeat, setRepeat] = useState("");

  const change = useMutation({
    mutationFn: () => api.changePassword(current, next),
    onSuccess: () => {
      toast.success(
        "Admin password changed",
        "Other browsers that were signed in with the old password have been signed out.",
      );
      setCurrent("");
      setNext("");
      setRepeat("");
    },
    onError: (e) =>
      toast.error("The password was not changed", e instanceof ApiError ? e.message : undefined),
  });

  const tooShort = next.length > 0 && [...next].length < MIN_PASSWORD_LENGTH;
  const mismatch = repeat.length > 0 && repeat !== next;
  const ready =
    current.length > 0 && [...next].length >= MIN_PASSWORD_LENGTH && repeat === next;

  return (
    <Card className="max-w-xl">
      <CardHeader>
        <CardTitle className="text-base">Admin password</CardTitle>
        <CardDescription>
          The password that signs in with full access, without a Steam account. It is stored as a
          hash, so it cannot be shown. If it is ever forgotten, run{" "}
          <span className="font-mono text-xs">ideal reset-password</span> on the machine Ideal runs
          on.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form
          className="flex flex-col gap-4 text-sm"
          onSubmit={(e) => {
            e.preventDefault();
            if (ready) change.mutate();
          }}
        >
          <div className="flex flex-col gap-2">
            <Label htmlFor="pw-current">Current password</Label>
            <Input
              id="pw-current"
              type="password"
              autoComplete="current-password"
              value={current}
              onChange={(e) => setCurrent(e.target.value)}
              className="font-mono"
            />
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="flex flex-col gap-2">
              <Label htmlFor="pw-new">New password</Label>
              <Input
                id="pw-new"
                type="password"
                autoComplete="new-password"
                value={next}
                onChange={(e) => setNext(e.target.value)}
                className="font-mono"
              />
              <p className={tooShort ? "text-xs text-destructive" : "text-xs text-muted-foreground"}>
                At least {MIN_PASSWORD_LENGTH} characters.
              </p>
            </div>
            <div className="flex flex-col gap-2">
              <Label htmlFor="pw-repeat">Repeat the new password</Label>
              <Input
                id="pw-repeat"
                type="password"
                autoComplete="new-password"
                value={repeat}
                onChange={(e) => setRepeat(e.target.value)}
                className="font-mono"
              />
              {mismatch && <p className="text-xs text-destructive">The two passwords differ.</p>}
            </div>
          </div>
          <div>
            <Button type="submit" disabled={change.isPending || !ready}>
              {change.isPending && <Loader2 className="size-4 animate-spin" />}
              Change password
            </Button>
          </div>
        </form>
      </CardContent>
    </Card>
  );
}
