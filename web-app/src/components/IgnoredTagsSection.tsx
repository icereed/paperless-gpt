import axios from "axios";
import React, { useEffect, useRef, useState } from "react";
import { ReactTags } from "react-tag-autocomplete";
import { TagOption } from "../DocumentProcessor";
import Button from "./ui/Button";

type LoadState = "loading" | "ready" | "error";

/**
 * Workflow tags removed from a document whenever a suggestion is applied.
 * The list is independent of the embedding index.
 */
const IgnoredTagsSection: React.FC = () => {
  const [ignoredTags, setIgnoredTags] = useState<string[]>([]);
  const [availableTags, setAvailableTags] = useState<TagOption[]>([]);
  const [loadState, setLoadState] = useState<LoadState>("loading");
  const [savingTags, setSavingTags] = useState(false);
  const [tagsMessage, setTagsMessage] = useState<string | null>(null);
  const [tagsError, setTagsError] = useState<string | null>(null);
  const request = useRef(0);

  const loadIgnoredTags = () => {
    const current = ++request.current;
    axios
      .get("./api/settings")
      .then((response) => {
        if (current !== request.current) return;
        const tags = response.data?.settings?.ignored_tags;
        setIgnoredTags(Array.isArray(tags) ? tags.filter((tag) => typeof tag === "string") : []);
        setLoadState("ready");
        setTagsError(null);
      })
      .catch((error: unknown) => {
        console.error("Failed to load ignored tags:", error);
        if (current !== request.current) return;
        setLoadState("error");
        setTagsError("Could not load the tags to remove.");
      });
  };

  useEffect(() => {
    loadIgnoredTags();
    return () => {
      request.current += 1;
    };
  }, []);

  const retryLoad = () => {
    setLoadState("loading");
    setTagsError(null);
    loadIgnoredTags();
  };

  useEffect(() => {
    let cancelled = false;
    axios
      .get<Record<string, number>>("./api/tags")
      .then((response) => {
        if (cancelled) return;
        setAvailableTags(
          Object.keys(response.data || {}).map((tag) => ({ id: tag, name: tag }))
        );
      })
      .catch((error: unknown) => {
        console.error("Failed to load tags:", error);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const saveIgnoredTags = () => {
    if (loadState !== "ready") return;
    setSavingTags(true);
    setTagsError(null);
    setTagsMessage(null);
    axios
      .get("./api/settings")
      .then((response) => {
        const current = response.data?.settings ?? {};
        return axios.post("./api/settings", { ...current, ignored_tags: ignoredTags });
      })
      .then(() => {
        setTagsMessage(ignoredTags.length === 0 ? "No tags will be removed." : "Saved.");
      })
      .catch((error: unknown) => {
        console.error("Failed to save ignored tags:", error);
        setTagsError("Could not save the tags to remove.");
      })
      .finally(() => setSavingTags(false));
  };

  const canEdit = loadState === "ready" && !savingTags;

  return (
    <section
      aria-labelledby="ignored-tags-heading"
      className="rounded-lg border border-line bg-surface p-6"
    >
      <h2 id="ignored-tags-heading" className="text-lg font-semibold">
        Tags to remove when processing
      </h2>
      <p className="mt-2 max-w-prose text-sm text-muted">
        Inbox and review tags can mark work that is still in progress. They are left out of
        suggestions and similar documents. Applying a suggestion removes them from the document,
        including a tag that is already on it, whether or not new tags were generated. Search the
        tags in paperless-ngx, or type a name that is not listed.
      </p>

      {loadState === "loading" && (
        <p className="mt-4 text-sm text-muted" role="status">
          Loading tags…
        </p>
      )}

      {loadState === "error" && (
        <div className="mt-4">
          <Button variant="secondary" onClick={retryLoad}>
            Try again
          </Button>
        </div>
      )}

      {loadState !== "error" && (
        <div className="mt-4 flex flex-col gap-2 sm:flex-row sm:items-start">
          <div className="min-w-0 flex-1">
            <ReactTags
              selected={ignoredTags.map((tag, index) => ({
                id: index.toString(),
                name: tag,
                label: tag,
                value: index.toString(),
              }))}
              suggestions={availableTags
                .filter(
                  (tag) =>
                    !ignoredTags.some((selected) => selected.toLowerCase() === tag.name.toLowerCase())
                )
                .sort((a, b) => a.name.localeCompare(b.name))
                .map((tag) => ({
                  id: tag.id,
                  name: tag.name,
                  label: tag.name,
                  value: tag.id,
                }))}
              onAdd={(tag) => {
                if (!canEdit) return;
                const name = String(tag.label).trim();
                if (!name) return;
                setIgnoredTags((current) =>
                  current.some((item) => item.toLowerCase() === name.toLowerCase())
                    ? current
                    : [...current, name]
                );
                setTagsMessage(null);
              }}
              onDelete={(index) => {
                if (!canEdit) return;
                setIgnoredTags((current) => current.filter((_, item) => item !== index));
                setTagsMessage(null);
              }}
              allowNew
              placeholderText="Add a tag"
              labelText="Tags to remove when processing"
              isDisabled={!canEdit}
            />
          </div>
          <Button variant="secondary" loading={savingTags} disabled={!canEdit} onClick={saveIgnoredTags}>
            Save
          </Button>
        </div>
      )}

      {tagsMessage && (
        <p className="mt-2 text-sm text-muted" role="status">
          {tagsMessage}
        </p>
      )}
      {tagsError && (
        <p className="mt-2 text-sm text-neg" role="alert">
          {tagsError}
        </p>
      )}
    </section>
  );
};

export default IgnoredTagsSection;
