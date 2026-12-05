package ocr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMistralBaseURLFromEnv(t *testing.T) {
	t.Setenv("MISTRAL_BASE_URL", "")
	assert.Equal(t, DefaultMistralBaseURL, MistralBaseURLFromEnv())

	t.Setenv("MISTRAL_BASE_URL", " https://api.eu.mistral.ai/v1/ ")
	assert.Equal(t, "https://api.eu.mistral.ai/v1", MistralBaseURLFromEnv())
}

func TestMistralServerURL(t *testing.T) {
	assert.Equal(t, "https://api.mistral.ai", MistralServerURL("https://api.mistral.ai/v1"))
	assert.Equal(t, "https://api.eu.mistral.ai", MistralServerURL("https://api.eu.mistral.ai/v1/"))
	assert.Equal(t, "http://proxy.local", MistralServerURL("http://proxy.local"))
}

// regionalServer mimics a regional endpoint: /v1/ocr works, the Files API does not exist.
func regionalServer(t *testing.T, gotDocType *string, gotDocURL *string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/ocr" {
			var req MistralOCRRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			*gotDocType = req.Document.Type
			*gotDocURL = req.Document.DocumentURL
			handleOCRRequest(w, r)
			return
		}
		http.NotFound(w, r)
	}))
}

func TestMistralOCRProvider_CustomBaseURL_Image(t *testing.T) {
	var docType, docURL string
	server := regionalServer(t, &docType, &docURL)
	defer server.Close()

	provider, err := newMistralOCRProvider(Config{
		MistralAPIKey:  "test-key",
		MistralBaseURL: server.URL + "/v1/",
	})
	require.NoError(t, err)

	result, err := provider.ProcessImage(context.Background(), []byte("test image data"), 1)
	require.NoError(t, err)
	assert.Equal(t, "Test OCR output", result.Text)
	assert.Equal(t, "image_url", docType)
}

func TestMistralOCRProvider_CustomBaseURL_PDFInline(t *testing.T) {
	var docType, docURL string
	server := regionalServer(t, &docType, &docURL)
	defer server.Close()

	provider, err := newMistralOCRProvider(Config{
		MistralAPIKey:    "test-key",
		MistralBaseURL:   server.URL + "/v1",
		MistralPDFInline: true,
	})
	require.NoError(t, err)

	result, err := provider.ProcessImage(context.Background(), minimalPDF(), 1)
	require.NoError(t, err)
	assert.Equal(t, "Test OCR output", result.Text)
	assert.Equal(t, "document_url", docType)
	assert.True(t, strings.HasPrefix(docURL, "data:application/pdf;base64,"))
}

func TestMistralOCRProvider_CustomBaseURL_PDFUploadFailsWithoutFilesAPI(t *testing.T) {
	var docType, docURL string
	server := regionalServer(t, &docType, &docURL)
	defer server.Close()

	provider, err := newMistralOCRProvider(Config{
		MistralAPIKey:  "test-key",
		MistralBaseURL: server.URL + "/v1",
	})
	require.NoError(t, err)

	// Without MistralPDFInline the provider still uses the Files API, which the
	// regional mock does not serve, so the upload must fail against the custom URL.
	_, err = provider.ProcessImage(context.Background(), minimalPDF(), 1)
	assert.Error(t, err)
}

func TestMistralOCRProvider_Timeout(t *testing.T) {
	p, err := newMistralOCRProvider(Config{MistralAPIKey: "k"})
	require.NoError(t, err)
	assert.Equal(t, defaultMistralOCRTimeout, p.(*MistralOCRProvider).requestTimeout())

	p, err = newMistralOCRProvider(Config{MistralAPIKey: "k", MistralOCRTimeout: 180})
	require.NoError(t, err)
	assert.Equal(t, 180*time.Second, p.(*MistralOCRProvider).requestTimeout())
}
