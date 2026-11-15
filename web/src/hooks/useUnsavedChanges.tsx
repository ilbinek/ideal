import * as React from "react";
import { useBlocker } from "react-router-dom";
import { useConfirm } from "@/components/ui/confirm";

interface UnsavedChanges {
  mark: (id: string, label: string) => void;
  clear: (id: string) => void;
  /** Resolves true when nothing is unsaved, or the user agrees to lose it. */
  confirmDiscard: () => Promise<boolean>;
}

const UnsavedChangesContext = React.createContext<UnsavedChanges | null>(null);

function joinLabels(labels: string[]): string {
  const unique = [...new Set(labels)];
  if (unique.length <= 1) return unique[0] ?? "this page";
  return `${unique.slice(0, -1).join(", ")} and ${unique[unique.length - 1]}`;
}

/**
 * Keeps track of forms with unsaved edits and asks before they are lost: when
 * the user goes to another page or another tab of the same page, and when the
 * browser tab is closed or reloaded. Forms report themselves with
 * useUnsavedChanges. Must be rendered inside the router.
 */
export function UnsavedChangesProvider({ children }: { children: React.ReactNode }) {
  const confirm = useConfirm();
  const unsaved = React.useRef(new Map<string, string>());

  const confirmDiscard = React.useCallback(async () => {
    if (unsaved.current.size === 0) return true;
    return confirm({
      title: "Discard unsaved changes?",
      description: `Your changes to ${joinLabels([...unsaved.current.values()])} have not been saved.`,
      confirmLabel: "Discard changes",
      cancelLabel: "Keep editing",
      destructive: true,
    });
  }, [confirm]);

  // A tab of a page lives in the address too (?tab=), so a change of either
  // part of the address can take the user away from a form.
  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      unsaved.current.size > 0 &&
      (currentLocation.pathname !== nextLocation.pathname ||
        currentLocation.search !== nextLocation.search),
  );

  React.useEffect(() => {
    if (blocker.state !== "blocked") return;
    let stale = false;
    void confirmDiscard().then((ok) => {
      if (stale) return;
      if (ok) {
        // The forms being left are about to go away; forget them now so the
        // navigation that follows is not held up a second time.
        unsaved.current.clear();
        blocker.proceed();
      } else {
        blocker.reset();
      }
    });
    return () => {
      stale = true;
    };
  }, [blocker, confirmDiscard]);

  // Closing or reloading the browser tab: the browser shows its own prompt.
  React.useEffect(() => {
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      if (unsaved.current.size === 0) return;
      e.preventDefault();
      e.returnValue = "";
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, []);

  const value = React.useMemo<UnsavedChanges>(
    () => ({
      mark: (id, label) => {
        unsaved.current.set(id, label);
      },
      clear: (id) => {
        unsaved.current.delete(id);
      },
      confirmDiscard,
    }),
    [confirmDiscard],
  );

  return <UnsavedChangesContext.Provider value={value}>{children}</UnsavedChangesContext.Provider>;
}

function useContextOrThrow(): UnsavedChanges {
  const ctx = React.useContext(UnsavedChangesContext);
  if (!ctx) throw new Error("useUnsavedChanges must be used within UnsavedChangesProvider");
  return ctx;
}

/**
 * Tells the app that a form has edits that are not saved. `label` names what
 * would be lost, as it reads after "Your changes to …", e.g. "the mod list".
 */
export function useUnsavedChanges(label: string, dirty: boolean) {
  const ctx = useContextOrThrow();
  const id = React.useId();
  React.useEffect(() => {
    if (!dirty) return;
    ctx.mark(id, label);
    return () => ctx.clear(id);
  }, [ctx, id, label, dirty]);
}

/**
 * For switching between things inside one form, such as the file a config
 * editor shows: resolves true when nothing is unsaved or the user agrees to
 * lose it.
 */
export function useConfirmDiscard(): () => Promise<boolean> {
  return useContextOrThrow().confirmDiscard;
}
