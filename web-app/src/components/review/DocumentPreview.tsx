import {
  ArrowTopRightOnSquareIcon,
  MagnifyingGlassMinusIcon,
  MagnifyingGlassPlusIcon,
  XMarkIcon,
} from "@heroicons/react/24/outline";
import React, { useEffect, useRef, useState } from "react";

interface DocumentPreviewProps {
  documentId: number;
  title: string;
  onClose: () => void;
  /** Give the preview its own history entry so Back closes it (page view). */
  useHistory?: boolean;
}

const ZOOM_STEPS = [1, 1.5, 2, 3, 4];
// Upper bound on pages we try to render; pages load one after another and
// stop at the first one the backend reports as missing.
const MAX_PAGES = 50;

/**
 * Full-screen, closable page viewer. Zoom is done by widening the pages inside a
 * scroll container (buttons or double-tap), so it works the same inside a modal
 * on touch devices, where browser pinch-zoom is unreliable.
 */
const DocumentPreview: React.FC<DocumentPreviewProps> = ({
  documentId,
  title,
  onClose,
  useHistory = false,
}) => {
  const [zoomIndex, setZoomIndex] = useState(0);
  const [pageCount, setPageCount] = useState(1);
  const [lastPage, setLastPage] = useState<number | null>(null);
  const [firstFailed, setFirstFailed] = useState(false);
  const closeRef = useRef<HTMLButtonElement>(null);
  const zoom = ZOOM_STEPS[zoomIndex];

  // With useHistory, closing goes through history.back() so the entry this
  // preview pushed is consumed; popstate then performs the actual close.
  const pushedRef = useRef(false);
  const requestClose = () => {
    if (pushedRef.current && window.history.state?.preview) {
      window.history.back();
    } else {
      onClose();
    }
  };

  useEffect(() => {
    if (!useHistory) return;
    // Guarded so a re-run effect (React StrictMode) never pushes a second entry.
    if (!pushedRef.current) {
      window.history.pushState({ ...(window.history.state || {}), preview: true }, "");
      pushedRef.current = true;
    }
    const onPop = (e: PopStateEvent) => {
      if (!(e.state as { preview?: boolean } | null)?.preview) {
        pushedRef.current = false;
        onClose();
      }
    };
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
    // Push exactly once per open preview.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const requestCloseRef = useRef(requestClose);
  useEffect(() => {
    requestCloseRef.current = requestClose;
  });

  useEffect(() => {
    closeRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        // Keep Escape from also closing the review dialog underneath.
        e.stopPropagation();
        requestCloseRef.current();
      }
    };
    document.addEventListener("keydown", onKey, true);
    return () => document.removeEventListener("keydown", onKey, true);
  }, []);

  const zoomIn = () => setZoomIndex((i) => Math.min(i + 1, ZOOM_STEPS.length - 1));
  const zoomOut = () => setZoomIndex((i) => Math.max(i - 1, 0));
  const toggleZoom = () => setZoomIndex((i) => (i === 0 ? 2 : 0));

  const pages = Array.from({ length: pageCount }, (_, i) => i);
  const iconButton =
    "rounded-md p-2 text-white/80 hover:bg-white/10 hover:text-white disabled:opacity-40";

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={`Preview of “${title}”`}
      className="fixed inset-0 z-[1000] flex flex-col bg-neutral-950"
      // Rendered inside the review dialog (so its focus trap and outside-click
      // handling treat it as part of the dialog); keep review shortcuts
      // (j/k/a/s/e) from firing while the preview is open.
      onKeyDown={(e) => e.stopPropagation()}
    >
      <div className="flex shrink-0 items-center gap-1 px-2 py-2 text-white">
        <span className="min-w-0 flex-1 truncate px-2 text-sm">{title}</span>
        <button
          type="button"
          onClick={zoomOut}
          disabled={zoomIndex === 0}
          aria-label="Zoom out"
          className={iconButton}
        >
          <MagnifyingGlassMinusIcon className="h-5 w-5" aria-hidden="true" />
        </button>
        <span className="w-10 text-center text-xs tabular-nums">
          {Math.round(zoom * 100)}%
        </span>
        <button
          type="button"
          onClick={zoomIn}
          disabled={zoomIndex === ZOOM_STEPS.length - 1}
          aria-label="Zoom in"
          className={iconButton}
        >
          <MagnifyingGlassPlusIcon className="h-5 w-5" aria-hidden="true" />
        </button>
        <a
          href={`./api/documents/${documentId}/pages/0/image`}
          target="_blank"
          rel="noreferrer"
          aria-label="Open first page in a new tab"
          title="Open in a new tab"
          className={iconButton}
        >
          <ArrowTopRightOnSquareIcon className="h-5 w-5" aria-hidden="true" />
        </a>
        <button
          ref={closeRef}
          type="button"
          onClick={requestClose}
          aria-label="Close preview"
          className={iconButton}
        >
          <XMarkIcon className="h-6 w-6" aria-hidden="true" />
        </button>
      </div>

      <div className="min-h-0 flex-1 overflow-auto overscroll-contain [touch-action:pan-x_pan-y_pinch-zoom]">
        {firstFailed ? (
          <div className="flex h-full items-center justify-center p-6 text-center text-sm text-white/80">
            The page images could not be loaded for this document.
          </div>
        ) : (
          <div
            className="mx-auto flex flex-col items-center gap-3 p-3"
            style={{ width: `${zoom * 100}%`, maxWidth: zoom === 1 ? "56rem" : "none" }}
            onDoubleClick={toggleZoom}
          >
            {pages.map((page) => (
              <img
                key={page}
                src={`./api/documents/${documentId}/pages/${page}/image`}
                alt={`Page ${page + 1}`}
                className="w-full rounded bg-white shadow-lg"
                draggable={false}
                onLoad={() => {
                  if (page === pageCount - 1 && pageCount < MAX_PAGES) {
                    setPageCount(pageCount + 1);
                  }
                }}
                onError={() => {
                  if (page === 0) setFirstFailed(true);
                  else setLastPage(page);
                }}
                style={lastPage !== null && page >= lastPage ? { display: "none" } : undefined}
              />
            ))}
          </div>
        )}
      </div>
      <p className="shrink-0 py-1 text-center text-[11px] text-white/50">
        Double-tap to zoom · scroll to pan
      </p>
    </div>
  );
};

export default DocumentPreview;
