export type FocusMode = "modal" | "page";

// Touch-first or narrow screens get the page view when the input method is
// unknown (keyboard activation). Matches the sidebar's md breakpoint.
function prefersPage(): boolean {
  if (typeof window === "undefined" || !window.matchMedia) return false;
  return (
    window.matchMedia("(pointer: coarse)").matches ||
    window.matchMedia("(max-width: 767px)").matches
  );
}

/**
 * Pick how focus review opens from the pointer that pressed the button:
 * finger or pen -> a normal page (native scrolling, zoom and Back on touch
 * browsers); mouse -> the dialog. Keyboard presses report no pointer, so they
 * fall back to the device check.
 */
export function focusModeFor(pointerType: string | null | undefined): FocusMode {
  if (pointerType === "touch" || pointerType === "pen") return "page";
  if (pointerType === "mouse") return "modal";
  return prefersPage() ? "page" : "modal";
}
