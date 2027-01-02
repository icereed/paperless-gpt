import {
  CheckCircleIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  DocumentIcon,
  XMarkIcon,
} from "@heroicons/react/24/outline";
import React, { useRef, useState } from "react";
import classNames from "classnames";
import { DocumentSuggestion, TagOption } from "../../DocumentProcessor";
import Button from "../ui/Button";
import Modal from "../ui/Modal";
import {
  Decision,
  FieldKey,
  SuggestionEditHandlers,
  countChanges,
} from "./fields";
import DocumentPreview from "./DocumentPreview";
import { FocusMode } from "./openMode";
import SuggestionFields from "./SuggestionFields";

interface FocusReviewProps {
  items: DocumentSuggestion[];
  index: number;
  decisions: Record<number, Decision>;
  excludedMap: Record<number, Set<FieldKey>>;
  availableTags: TagOption[];
  handlers: SuggestionEditHandlers;
  onToggleField: (docId: number, key: FieldKey) => void;
  onApply: (docId: number) => void;
  onSkip: (docId: number) => void;
  onNavigate: (index: number) => void;
  onClose: () => void;
  applyingIds: Set<number>;
  /** "page" renders in the page flow (touch); "modal" in a dialog (mouse). */
  variant?: FocusMode;
}

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return (
    target.tagName === "INPUT" ||
    target.tagName === "TEXTAREA" ||
    target.isContentEditable
  );
}

/**
 * One document at a time: the scan and its OCR text on the left ("show the
 * work"), the field diffs on the right, and a keyboard-first flow (j/k/a/s).
 */
const FocusReview: React.FC<FocusReviewProps> = ({
  items,
  index,
  decisions,
  excludedMap,
  availableTags,
  handlers,
  onToggleField,
  onApply,
  onSkip,
  onNavigate,
  onClose,
  applyingIds,
  variant = "modal",
}) => {
  const isPage = variant === "page";
  const item = items[index];
  // Track thumbnail failures per document so navigating resets the fallback.
  const [thumbFailedFor, setThumbFailedFor] = useState<Set<number>>(
    () => new Set()
  );
  const panelRef = useRef<HTMLDivElement>(null);
  const [previewOpen, setPreviewOpen] = useState(false);

  if (!item) return null;

  const thumbFailed = thumbFailedFor.has(item.id);

  const decision = decisions[item.id] || "pending";
  const excluded = excludedMap[item.id] || new Set<FieldKey>();
  const changeCount = countChanges(item, excluded);
  const applying = applyingIds.has(item.id);

  const goPrev = () => onNavigate(index > 0 ? index - 1 : items.length - 1);
  const goNext = () => onNavigate(index < items.length - 1 ? index + 1 : 0);

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (isPage && e.key === "Escape") {
      e.preventDefault();
      onClose();
      return;
    }
    if (isEditableTarget(e.target)) return;
    switch (e.key) {
      case "j":
      case "ArrowRight":
        e.preventDefault();
        goNext();
        break;
      case "k":
      case "ArrowLeft":
        e.preventDefault();
        goPrev();
        break;
      case "a":
        e.preventDefault();
        if (decision === "pending" && !applying) {
          onApply(item.id);
          goNext();
        }
        break;
      case "s":
        e.preventDefault();
        if (decision === "pending" && !applying) {
          onSkip(item.id);
          goNext();
        }
        break;
      case "e": {
        e.preventDefault();
        const input = panelRef.current?.querySelector<HTMLInputElement>(
          "input[type='text']:not(:disabled)"
        );
        input?.focus();
        input?.select();
        break;
      }
    }
  };

  const body = (
      // Focus starts on the panel itself (not the first input) so j/k/a/s work immediately.
      <div
        ref={panelRef}
        tabIndex={-1}
        className={
          isPage
            ? "flex flex-col outline-none"
            : "flex min-h-0 flex-1 flex-col outline-none"
        }
        onKeyDown={handleKeyDown}
      >
        <header
          className={classNames(
            "flex shrink-0 items-center justify-between gap-2 border-b border-line px-3 py-2 sm:gap-4 sm:px-5 sm:py-3",
            isPage && "sticky top-0 z-sticky bg-surface"
          )}
        >
          <div className="flex min-w-0 items-center gap-3">
            {isPage && (
              <button
                type="button"
                onClick={onClose}
                aria-label="Back to list"
                className="-ml-1 inline-flex shrink-0 items-center gap-0.5 rounded-md p-2 text-sm text-muted hover:bg-surface-2 hover:text-ink"
              >
                <ChevronLeftIcon className="h-5 w-5" aria-hidden="true" />
                <span className="hidden sm:inline">Back to list</span>
              </button>
            )}
            <h3
              className="truncate text-sm font-medium"
              title={item.original_document.title}
            >
              {item.original_document.title}
            </h3>
            {decision === "applied" && (
              <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-pos-tint px-2 py-0.5 text-xs font-medium text-pos">
                <CheckCircleIcon className="h-3.5 w-3.5" aria-hidden="true" />
                Applied
              </span>
            )}
            {(decision === "skipped" || decision === "discarded") && (
              <span className="shrink-0 rounded-full bg-surface-2 px-2 py-0.5 text-xs font-medium text-muted">
                {decision === "skipped" ? "Skipped" : "Discarded"}
              </span>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-1">
            <span className="mr-1 text-xs tabular-nums text-faint sm:mr-2">
              <span className="hidden sm:inline">Document </span>{index + 1}<span className="hidden sm:inline">&nbsp;of&nbsp;</span><span className="sm:hidden">/</span>{items.length}
            </span>
            <button
              type="button"
              onClick={goPrev}
              aria-label="Previous document"
              className="rounded-md p-2 text-muted hover:bg-surface-2 hover:text-ink sm:p-1.5"
            >
              <ChevronLeftIcon className="h-4 w-4" aria-hidden="true" />
            </button>
            <button
              type="button"
              onClick={goNext}
              aria-label="Next document"
              className="rounded-md p-2 text-muted hover:bg-surface-2 hover:text-ink sm:p-1.5"
            >
              <ChevronRightIcon className="h-4 w-4" aria-hidden="true" />
            </button>
            {!isPage && (
            <button
              type="button"
              onClick={onClose}
              aria-label="Close focus view"
              className="ml-1 rounded-md p-2 sm:p-1.5 text-muted hover:bg-surface-2 hover:text-ink"
            >
              <XMarkIcon className="h-4 w-4" aria-hidden="true" />
            </button>
            )}
          </div>
        </header>

        <div className={isPage ? "flex" : "flex min-h-0 flex-1"}>
          <div
            className={classNames(
              "hidden min-h-0 w-1/2 flex-col border-r border-line bg-surface-2",
              !isPage && "md:flex"
            )}
          >
            <div className="flex shrink-0 items-center justify-center border-b border-line p-4">
              {thumbFailed ? (
                <div className="flex h-40 w-32 items-center justify-center rounded border border-line bg-surface">
                  <DocumentIcon
                    className="h-10 w-10 text-faint"
                    aria-hidden="true"
                  />
                </div>
              ) : (
                <button
                  type="button"
                  onClick={() => setPreviewOpen(true)}
                  title="Open preview"
                  className="cursor-zoom-in rounded focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary"
                >
                  <img
                    src={`./api/documents/${item.id}/thumb`}
                    alt={`Scan preview of “${item.original_document.title}” (open full preview)`}
                    className="max-h-56 rounded border border-line bg-surface object-contain shadow-card"
                    onError={() =>
                      setThumbFailedFor((prev) => new Set(prev).add(item.id))
                    }
                  />
                </button>
              )}
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto p-4">
              <h4 className="text-xs font-medium text-muted">
                Extracted text (what the AI read)
              </h4>
              <p className="mt-2 whitespace-pre-wrap text-sm leading-relaxed text-ink">
                {item.original_document.content || "No text extracted."}
              </p>
            </div>
          </div>

          <div
            className={classNames(
              "flex w-full flex-col",
              !isPage && "min-h-0 md:w-1/2"
            )}
          >
            <div
              className={classNames(
                "px-4 py-2 sm:px-5",
                !isPage && "min-h-0 flex-1 overflow-y-auto"
              )}
            >
              {!thumbFailed && (
                <button
                  type="button"
                  onClick={() => setPreviewOpen(true)}
                  className={classNames(
                    "mb-2 mt-2 flex w-full items-center gap-3 rounded-md border border-line bg-surface-2 p-2 text-left",
                    !isPage && "md:hidden"
                  )}
                >
                  <img
                    src={`./api/documents/${item.id}/thumb`}
                    alt=""
                    className="h-20 w-16 shrink-0 rounded border border-line bg-surface object-cover object-top"
                    onError={() =>
                      setThumbFailedFor((prev) => new Set(prev).add(item.id))
                    }
                  />
                  <span className="text-sm text-muted">Tap to view the document</span>
                </button>
              )}
              <SuggestionFields
                suggestion={item}
                availableTags={availableTags}
                excluded={excluded}
                onToggleField={onToggleField}
                handlers={handlers}
                disabled={decision !== "pending" || applying}
              />
              {isPage && (
                <details className="mt-2 border-t border-line py-3">
                  <summary className="cursor-pointer text-sm text-muted">
                    Extracted text (what the AI read)
                  </summary>
                  <p className="mt-2 whitespace-pre-wrap break-words text-sm leading-relaxed text-ink">
                    {item.original_document.content || "No text extracted."}
                  </p>
                </details>
              )}
            </div>
            <footer
              className={classNames(
                "flex shrink-0 items-center justify-between gap-3 border-t border-line px-4 py-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] sm:px-5",
                isPage && "sticky bottom-0 z-sticky bg-surface"
              )}
            >
              <p className="hidden text-xs text-faint sm:block" aria-hidden="true">
                <kbd className="rounded border border-line bg-surface-2 px-1">j</kbd>/
                <kbd className="rounded border border-line bg-surface-2 px-1">k</kbd>{" "}
                documents ·{" "}
                <kbd className="rounded border border-line bg-surface-2 px-1">a</kbd>{" "}
                apply ·{" "}
                <kbd className="rounded border border-line bg-surface-2 px-1">s</kbd>{" "}
                skip ·{" "}
                <kbd className="rounded border border-line bg-surface-2 px-1">esc</kbd>{" "}
                close
              </p>
              {decision === "pending" ? (
                <div className="flex gap-2">
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={applying}
                    onClick={() => {
                      onSkip(item.id);
                      goNext();
                    }}
                  >
                    Skip
                  </Button>
                  <Button
                    size="sm"
                    variant="primary"
                    loading={applying}
                    onClick={() => {
                      onApply(item.id);
                      goNext();
                    }}
                  >
                    Apply
                    {changeCount > 0 && (
                      <span className="tabular-nums">({changeCount})</span>
                    )}
                  </Button>
                </div>
              ) : (
                <span className="text-xs text-faint">
                  Decided — use j/k to keep reviewing.
                </span>
              )}
            </footer>
          </div>
        </div>
      </div>
  );

  const preview = previewOpen && (
    <DocumentPreview
      documentId={item.id}
      title={item.original_document.title}
      onClose={() => setPreviewOpen(false)}
      useHistory={isPage}
    />
  );

  if (isPage) {
    return (
      <section
        aria-label={`Review: ${item.original_document.title}`}
        className="focus-review-page -mx-4 -my-8 bg-surface sm:-mx-6"
      >
        {body}
        {preview}
      </section>
    );
  }

  return (
    <Modal
      open
      onClose={onClose}
      size="focus"
      hideTitle
      title={`Focus view: ${item.original_document.title}`}
      initialFocus={panelRef}
    >
      {body}
      {preview}
    </Modal>
  );
};

export default FocusReview;
