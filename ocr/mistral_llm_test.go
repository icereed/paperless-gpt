package ocr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	mistral "github.com/bencouture/mistralai-go"
	mistralLangchain "github.com/bencouture/mistralai-go/langchain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcessImage_MistralContentBlocks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content []struct {
					Type string `json:"type"`
				} `json:"content"`
			} `json:"messages"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		require.Len(t, body.Messages, 1)
		require.Len(t, body.Messages[0].Content, 2)
		assert.Equal(t, "image_url", body.Messages[0].Content[0].Type)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":[{"type":"thinking"},{"type":"text","text":"ocr text"}]},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	llm, err := mistralLangchain.New("test-key", "vision", mistral.WithBaseURL(srv.URL))
	require.NoError(t, err)
	provider := &LLMProvider{provider: "mistral", model: "vision", llm: llm, prompt: "Read"}
	result, err := provider.ProcessImage(context.Background(), testJPEG(t), 1)
	require.NoError(t, err)
	assert.Equal(t, "ocr text", result.Text)
}
