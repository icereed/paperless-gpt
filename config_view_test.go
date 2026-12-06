package main

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func findEntry(entries []ConfigEntry, name string) *ConfigEntry {
	for i := range entries {
		if entries[i].Name == name {
			return &entries[i]
		}
	}
	return nil
}

func TestBuildConfigEntriesNeverExposesSecrets(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-super-secret-value")

	entries := buildConfigEntries()
	e := findEntry(entries, "OPENAI_API_KEY")
	require.NotNil(t, e)
	assert.True(t, e.Secret)
	assert.True(t, e.IsSet, "a set secret reports is_set=true")
	assert.Empty(t, e.Value, "a secret value must never be emitted")
	assert.Equal(t, "env", e.Source)
}

func TestBuildConfigEntriesNeverExposesOllamaHeaders(t *testing.T) {
	t.Setenv("OLLAMA_HEADERS", "Authorization=Bearer private-token,X-API-Key=private-key")

	e := findEntry(buildConfigEntries(), "OLLAMA_HEADERS")
	require.NotNil(t, e)
	assert.True(t, e.Secret)
	assert.True(t, e.IsSet)
	assert.Empty(t, e.Value, "credential-bearing headers must not appear in configuration responses")
	assert.Equal(t, "env", e.Source)
}

func TestBuildConfigEntriesScrubsURLUserinfo(t *testing.T) {
	t.Setenv("PAPERLESS_BASE_URL", "https://user:hunter2@paperless.example.com:8000")

	e := findEntry(buildConfigEntries(), "PAPERLESS_BASE_URL")
	require.NotNil(t, e)
	assert.NotContains(t, e.Value, "hunter2", "embedded credentials must be scrubbed")
	assert.Contains(t, e.Value, "paperless.example.com")
}

func TestBuildConfigEntriesReportsSavedOverride(t *testing.T) {
	settingsMutex.Lock()
	orig := settings
	limit := 11
	settings.OCR = OCRDefaults{LimitPages: &limit}
	settingsMutex.Unlock()
	defer func() {
		settingsMutex.Lock()
		settings = orig
		settingsMutex.Unlock()
	}()

	e := findEntry(buildConfigEntries(), "OCR_LIMIT_PAGES")
	require.NotNil(t, e)
	assert.Equal(t, "saved", e.Source)
	assert.Equal(t, "11", e.Value)
	assert.Equal(t, "/ocr", e.EditableAt)
}

func TestBuildConfigEntriesUnsetIsDefault(t *testing.T) {
	// PAPERLESS_PUBLIC_URL is unlikely to be set in the test environment.
	if _, set := os.LookupEnv("PAPERLESS_PUBLIC_URL"); set {
		t.Skip("PAPERLESS_PUBLIC_URL is set in this environment")
	}
	e := findEntry(buildConfigEntries(), "PAPERLESS_PUBLIC_URL")
	require.NotNil(t, e)
	assert.Equal(t, "default", e.Source)
	assert.False(t, e.IsSet)
	assert.Empty(t, e.Value)
}

func TestScrubURLUserinfo(t *testing.T) {
	assert.Equal(t, "http://host:8000", scrubURLUserinfo("http://host:8000"))
	assert.NotContains(t, scrubURLUserinfo("http://u:p@host:8000"), "p@")
	assert.Contains(t, scrubURLUserinfo("http://u:p@host:8000"), "host:8000")
	// non-URL input is returned unchanged
	assert.Equal(t, "not a url", scrubURLUserinfo("not a url"))
	// surrounding whitespace must not bypass the scrub
	scrubbed := scrubURLUserinfo(" https://u:secret@proxy.example/v1 ")
	assert.NotContains(t, scrubbed, "secret")
	assert.Equal(t, "https://***@proxy.example/v1", scrubbed)

	// values url.Parse rejects or misreads must not leak credentials either
	for in, want := range map[string]string{
		"https://u:p%zz@host/v1":  "https://***@host/v1",     // invalid escape
		"https://u:p w@host/v1":   "https://***@host/v1",     // invalid userinfo
		"https://u:p@host:abc/v1": "https://***@host:abc/v1", // invalid port
		"u:p@host/v1":             "***@host/v1",             // missing scheme
		"//u:p%zz@host/v1":        "//***@host/v1",           // scheme-relative, unparseable
	} {
		got := scrubURLUserinfo(in)
		assert.Equal(t, want, got, in)
		assert.NotContains(t, got, "u:p", in)
	}
	// an '@' outside the authority part is left alone
	assert.Equal(t, "https://host/v1?x=a@b", scrubURLUserinfo("https://host/v1?x=a@b"))
}

func TestBuildConfigEntries_ScrubsMistralBaseURL(t *testing.T) {
	t.Setenv("MISTRAL_BASE_URL", " https://u:secret@proxy.example/v1")
	e := findEntry(buildConfigEntries(), "MISTRAL_BASE_URL")
	require.NotNil(t, e)
	assert.Equal(t, "env", e.Source)
	assert.NotContains(t, e.Value, "secret")
	assert.Equal(t, "https://***@proxy.example/v1", e.Value)
}
