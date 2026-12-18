import { useCallback } from "react";

/** Center on opening, then let content grow below the same viewport anchor. */
export function useDialogAnchor() {
  return useCallback((panel: HTMLDivElement | null) => {
    if (!panel) return;
    const viewport = panel.ownerDocument.defaultView;
    if (!viewport) return;
    const toastViewport = panel.ownerDocument.querySelector<HTMLElement>(".toast-viewport");
    let top = 0;

    const clearNotifications = () => {
      if (toastViewport?.querySelector(".toast-item")) {
        top = Math.max(top, toastViewport.getBoundingClientRect().bottom + 12);
      }
      // Keep the lower anchor when a notification disappears; its dismissal
      // must not send the user's current control back up the screen.
      panel.style.setProperty("--dialog-anchor-top", `${top}px`);
    };
    const center = () => {
      panel.style.removeProperty("--dialog-anchor-top");
      top = Math.max(16, (viewport.innerHeight - panel.offsetHeight) / 2);
      clearNotifications();
    };

    center();
    // Content changes deliberately do not recenter the panel. A viewport
    // resize starts a new layout so a previously tall dialog still fits.
    viewport.addEventListener("resize", center);
    const observer = new ResizeObserver(clearNotifications);
    if (toastViewport) observer.observe(toastViewport);
    return () => {
      observer.disconnect();
      viewport.removeEventListener("resize", center);
      panel.style.removeProperty("--dialog-anchor-top");
    };
  }, []);
}
