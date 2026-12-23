package ocr

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestReadAnyDocProvider(t *testing.T, serverURL, apiKey string) *ReadAnyDocProvider {
	t.Helper()
	provider, err := NewProvider(Config{Provider: "readanydoc", ReadAnyDocURL: serverURL, ReadAnyDocAPIKey: apiKey})
	require.NoError(t, err)
	p := provider.(*ReadAnyDocProvider)
	p.httpClient.RetryWaitMin = 0
	p.httpClient.RetryWaitMax = 0
	p.httpClient.Logger = nil
	return p
}

func TestReadAnyDocProvider_RequiresURL(t *testing.T) {
	_, err := NewProvider(Config{Provider: "readanydoc"})
	assert.ErrorContains(t, err, "READANYDOC_URL")
}

func TestReadAnyDocProvider_ProcessImage(t *testing.T) {
	tests := []struct {
		name     string
		content  []byte
		filename string
	}{
		{"PDF", []byte("%PDF-1.7 dummy"), "document.pdf"},
		{"JPEG", []byte("\xFF\xD8\xFF dummy"), "page.jpg"},
		{"PNG", []byte("\x89PNG\x0D\x0A\x1A\x0A dummy"), "page.png"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer secret", r.Header.Get("Authorization"))
				f, fh, err := r.FormFile("file")
				if !assert.NoError(t, err) {
					return
				}
				defer f.Close()
				got, _ := io.ReadAll(f)
				assert.Equal(t, tt.content, got)
				assert.Equal(t, tt.filename, fh.Filename)
				io.WriteString(w, `{"file_id":"reducto://abc","presigned_url":null}`)
			})
			mux.HandleFunc("POST /parse", func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer secret", r.Header.Get("Authorization"))
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				assert.Equal(t, "reducto://abc", body["input"])
				assert.Equal(t, map[string]any{"table_output_format": "md"}, body["formatting"])
				io.WriteString(w, `{"job_id":"j1","result":{"type":"full","chunks":[{"content":"# Invoice"},{"content":" "},{"content":"Total 42"}]}}`)
			})
			server := httptest.NewServer(mux)
			defer server.Close()

			// A trailing slash in the configured URL must not break the paths
			result, err := newTestReadAnyDocProvider(t, server.URL+"/", "secret").ProcessImage(context.Background(), tt.content, 1)
			require.NoError(t, err)
			assert.Equal(t, "# Invoice\n\nTotal 42", result.Text)
			assert.Equal(t, map[string]string{"provider": "readanydoc", "job_id": "j1"}, result.Metadata)
		})
	}
}

func TestReadAnyDocProvider_LargeResultIsFetchedFromConfiguredServer(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"file_id":"reducto://abc"}`)
	})
	mux.HandleFunc("POST /parse", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"job_id":"j1","result":{"type":"url","url":"http://other-host.invalid/files/r1?token=t"}}`)
	})
	mux.HandleFunc("GET /files/r1", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "t", r.URL.Query().Get("token"))
		io.WriteString(w, `{"type":"full","chunks":[{"content":"long text"}]}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	result, err := newTestReadAnyDocProvider(t, server.URL, "").ProcessImage(context.Background(), []byte("%PDF-"), 0)
	require.NoError(t, err)
	assert.Equal(t, "long text", result.Text)
}

func TestReadAnyDocProvider_Errors(t *testing.T) {
	tests := []struct {
		name          string
		status        int
		body          string
		wantErr       string
		wantParseHits int32
	}{
		{"server error is not retried", 500, `{"detail":"model failed"}`, "status 500", 1},
		{"unavailable is retried", 503, "busy", "status 503", 4},
		{"unauthorized", 401, "no key", "status 401", 1},
		{"invalid JSON", 200, "not json", "error parsing JSON", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
				assert.Empty(t, r.Header.Get("Authorization"))
				io.WriteString(w, `{"file_id":"reducto://abc"}`)
			})
			mux.HandleFunc("POST /parse", func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			})
			server := httptest.NewServer(mux)
			defer server.Close()

			_, err := newTestReadAnyDocProvider(t, server.URL, "").ProcessImage(context.Background(), []byte("%PDF-"), 1)
			assert.ErrorContains(t, err, tt.wantErr)
			assert.Equal(t, tt.wantParseHits, hits.Load())
		})
	}
}
