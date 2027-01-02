import {
  ArrowsPointingOutIcon,
  CheckCircleIcon,
} from "@heroicons/react/24/outline";
import classNames from "classnames";
import React, { useRef } from "react";
import { DocumentSuggestion, TagOption } from "../DocumentProcessor";
import Button from "./ui/Button";
import {
  Decision,
  FieldKey,
  SuggestionEditHandlers,
  countChanges,
} from "./review/fields";
import SuggestionFields from "./review/SuggestionFields";

interface SuggestionCardProps {
  suggestion: DocumentSuggestion;
  availableTags: TagOption[];
  decision: Decision;
  excluded: Set<FieldKey>;
  onToggleField: (docId: number, key: FieldKey) => void;
  handlers: SuggestionEditHandlers;
  onApply: (docId: number) => void;
  onSkip: (docId: number) => void;
  /** Only for suggestions a workflow holds for approval. */
  onDiscard?: (docId: number) => void;
  /** pointerType of the press that opened it ("touch", "mouse", "pen"), or null for keyboard. */
  onOpenFocus: (docId: number, pointerType: string | null) => void;
  applying: boolean;
}

const SuggestionCard: React.FC<SuggestionCardProps> = ({
  suggestion,
  availableTags,
  decision,
  excluded,
  onToggleField,
  handlers,
  onApply,
  onSkip,
  onDiscard,
  onOpenFocus,
  applying,
}) => {
  const document = suggestion.original_document;
  const lastPointerType = useRef<string | null>(null);
  const changeCount = countChanges(suggestion, excluded);
  const decided = decision !== "pending";

  return (
    <article
      aria-label={`Suggestions for “${document.title}”`}
      className={classNames(
        "flex h-full flex-col rounded-lg border border-line bg-surface shadow-card",
        decided && "opacity-70"
      )}
    >
      <header className="flex items-start justify-between gap-2 border-b border-line px-4 py-3">
        <div className="min-w-0">
          <h3 className="truncate text-sm font-medium" title={document.title}>
            {document.title}
          </h3>
          <p className="mt-0.5 text-xs text-faint">
            {decision === "applied" ? (
              <span className="inline-flex items-center gap-1 text-pos">
                <CheckCircleIcon className="h-3.5 w-3.5" aria-hidden="true" />
                Applied — revert anytime in History
              </span>
            ) : decision === "skipped" ? (
              "Skipped — stays in the queue"
            ) : decision === "discarded" ? (
              "Discarded — nothing was written"
            ) : changeCount === 0 ? (
              "No changes suggested"
            ) : (
              `${changeCount} field ${changeCount === 1 ? "change" : "changes"}`
            )}
          </p>
          {suggestion.workflow_name && (
            <p className="mt-0.5 text-xs text-muted">
              From workflow: {suggestion.workflow_name}
            </p>
          )}
        </div>
        <button
          type="button"
          onPointerDown={(e) => {
            lastPointerType.current = e.pointerType;
          }}
          onClick={(e) => {
            // detail === 0 means keyboard activation: no pointer involved.
            const pointerType = e.detail === 0 ? null : lastPointerType.current;
            lastPointerType.current = null;
            onOpenFocus(suggestion.id, pointerType);
          }}
          aria-label={`Open “${document.title}” in focus view`}
          title="Focus view (document text + scan)"
          className="rounded-md p-1.5 text-muted transition-colors duration-150 ease-out-quart hover:bg-surface-2 hover:text-ink"
        >
          <ArrowsPointingOutIcon className="h-4 w-4" aria-hidden="true" />
        </button>
      </header>

      <div className="flex-1 px-4 py-1.5">
        <SuggestionFields
          suggestion={suggestion}
          availableTags={availableTags}
          excluded={excluded}
          onToggleField={onToggleField}
          handlers={handlers}
          disabled={decided || applying}
        />
      </div>

      {!decided && (
        <footer className="flex items-center justify-end gap-2 border-t border-line px-4 py-3">
          {onDiscard && suggestion.workflow_name && (
            <Button
              size="sm"
              variant="ghost"
              className="mr-auto"
              onClick={() => onDiscard(suggestion.id)}
              disabled={applying}
              title="Drop these suggestions and take the document out of the queue, without the completion tag"
            >
              Discard
            </Button>
          )}
          <Button
            size="sm"
            variant="ghost"
            onClick={() => onSkip(suggestion.id)}
            disabled={applying}
          >
            Skip
          </Button>
          <Button
            size="sm"
            variant="primary"
            onClick={() => onApply(suggestion.id)}
            loading={applying}
          >
            Apply
          </Button>
        </footer>
      )}
    </article>
  );
};

export default SuggestionCard;
