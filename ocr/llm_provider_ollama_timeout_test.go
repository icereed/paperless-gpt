package ocr

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// slowOllamaChat accepts /api/chat requests, records the Authorization header,
// then stalls for stall before answering. It models a generation that loops
// for a long time (issue #875/#1274).
func slowOllamaChat(t *testing.T, stall time.Duration) (*httptest.Server, <-chan string) {
	t.Helper()
	seen := make(chan string, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Authorization")
		select {
		case <-time.After(stall):
		case <-release:
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, `{"message":{"role":"assistant","content":"OCR text"},"done":true}`)
	}))
	t.Cleanup(func() {
		close(release)
		server.Close()
	})
	return server, seen
}

func newOllamaOCRProvider(t *testing.T) Provider {
	t.Helper()
	provider, err := NewProvider(Config{
		Provider:          "llm",
		VisionLLMProvider: "ollama",
		VisionLLMModel:    "test-model",
		VisionLLMPrompt:   "OCR",
	})
	require.NoError(t, err)
	return provider
}

// TestOllamaVisionOCRHonorsOllamaTimeoutSeconds is the regression test for
// issue #1274: OLLAMA_TIMEOUT_SECONDS reached the metadata model, but the
// Ollama client used for vision OCR was built with no timeout at all, so a
// stalled generation froze the whole background loop. OCR must abort at the
// configured timeout and return an error instead of blocking.
func TestOllamaVisionOCRHonorsOllamaTimeoutSeconds(t *testing.T) {
	t.Setenv("OLLAMA_HEADERS", "")
	t.Setenv("OLLAMA_TIMEOUT_SECONDS", "1")

	server, seen := slowOllamaChat(t, 6*time.Second)
	t.Setenv("OLLAMA_HOST", server.URL)
	provider := newOllamaOCRProvider(t)

	start := time.Now()
	_, err := provider.ProcessImage(context.Background(), testJPEG(t), 1)
	elapsed := time.Since(start)

	require.Error(t, err, "a stalled Ollama OCR request must fail at the timeout, not hang")
	assert.Less(t, elapsed, 4*time.Second, "OCR must abort at the configured timeout")
	select {
	case got := <-seen:
		assert.Empty(t, got, "no Authorization header should be sent without OLLAMA_HEADERS")
	case <-time.After(2 * time.Second):
		t.Fatal("OCR never reached the mocked Ollama server")
	}
}

// TestOllamaVisionOCRTimeoutKeepsHeaders verifies that with OLLAMA_HEADERS set
// the OCR client still injects the headers and applies the timeout on top of
// them.
func TestOllamaVisionOCRTimeoutKeepsHeaders(t *testing.T) {
	t.Setenv("OLLAMA_HEADERS", "Authorization=Bearer token123")
	t.Setenv("OLLAMA_TIMEOUT_SECONDS", "1")

	server, seen := slowOllamaChat(t, 6*time.Second)
	t.Setenv("OLLAMA_HOST", server.URL)
	provider := newOllamaOCRProvider(t)

	start := time.Now()
	_, err := provider.ProcessImage(context.Background(), testJPEG(t), 1)
	elapsed := time.Since(start)

	require.Error(t, err, "a stalled Ollama OCR request must fail at the timeout, not hang")
	assert.Less(t, elapsed, 4*time.Second, "OCR must abort at the configured timeout")
	select {
	case got := <-seen:
		assert.Equal(t, "Bearer token123", got, "OLLAMA_HEADERS must still be sent")
	case <-time.After(2 * time.Second):
		t.Fatal("OCR never reached the mocked Ollama server")
	}
}
