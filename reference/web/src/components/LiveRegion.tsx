import { useCallback, useState } from "react";
import type { Announce } from "../a11y/announcer";

/** O quê: região aria-live única e anunciador estável. Onde: Board (renderiza o elemento e passa announce às ações). */
export function useLiveRegion(): [React.ReactElement, Announce] {
  const [message, setMessage] = useState("");
  const [urgency, setUrgency] = useState<"polite" | "assertive">("polite");
  const announce: Announce = useCallback((next, nextUrgency = "polite") => {
    setMessage("");
    setUrgency(nextUrgency);
    queueMicrotask(() => setMessage(next));
  }, []);
  return [<div aria-live={urgency} aria-atomic="true" className="sr-only" data-testid="live-region">{message}</div>, announce];
}
