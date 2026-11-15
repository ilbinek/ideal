import * as React from "react";
import { useLiveEvent } from "@/hooks/useLiveStream";
import type { ProblemsView } from "@/lib/types";

const empty: ProblemsView = { problems: [], open: 0, unseen: 0 };

const ProblemsContext = React.createContext<ProblemsView>(empty);

/** The open problems this user may see, kept current by the live stream. */
export function useProblems() {
  return React.useContext(ProblemsContext);
}

export function ProblemsProvider({ children }: { children: React.ReactNode }) {
  const [view, setView] = React.useState<ProblemsView>(empty);

  const onMessage = React.useCallback((data: string) => {
    try {
      const parsed = JSON.parse(data) as Partial<ProblemsView> | null;
      setView({
        problems: parsed?.problems ?? [],
        open: parsed?.open ?? 0,
        unseen: parsed?.unseen ?? 0,
      });
    } catch {
      /* ignore malformed events */
    }
  }, []);

  useLiveEvent("problems", onMessage);

  return <ProblemsContext.Provider value={view}>{children}</ProblemsContext.Provider>;
}
