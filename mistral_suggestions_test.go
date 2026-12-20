package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"text/template"

	mistral "github.com/bencouture/mistralai-go"
	mistralLangchain "github.com/bencouture/mistralai-go/langchain"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSuggestions_MistralContentBlocks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/chat/completions", r.URL.Path)
		assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"private"}]},{"type":"text","text":"Invoice "},{"type":"text","text":"42"}]},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	llm, err := mistralLangchain.New("test-key", "mistral-large-4-0", mistral.WithBaseURL(srv.URL))
	require.NoError(t, err)
	app := &App{LLM: NewRateLimitedLLM(llm, getRateLimitConfig(false))}
	tmpl := template.Must(template.New("title").Parse("{{.Content}}"))
	title, err := app.getSuggestedTitle(context.Background(), "Invoice 42", "scan.pdf", logrus.WithField("test", t.Name()), tmpl)
	require.NoError(t, err)
	assert.Equal(t, "Invoice 42", title)
}
