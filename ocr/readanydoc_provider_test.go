package ocr

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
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
		{"unavailable is not retried", 503, "busy", "status 503", 1},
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

func TestReadAnyDocProvider_UploadIsRetried(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	_, err := newTestReadAnyDocProvider(t, server.URL, "").ProcessImage(context.Background(), []byte("%PDF-"), 1)
	assert.ErrorContains(t, err, "status 503")
	assert.Equal(t, int32(4), hits.Load())
}

func TestReadAnyDocProvider_Timeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/upload" {
			io.WriteString(w, `{"file_id":"reducto://abc"}`)
			return
		}
		<-release
	}))
	defer server.Close()
	defer close(release)

	p := newTestReadAnyDocProvider(t, server.URL, "")
	assert.Equal(t, readAnyDocDefaultTimeout, p.timeout)
	p.timeout = 200 * time.Millisecond
	_, err := p.ProcessImage(context.Background(), []byte("%PDF-"), 1)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestReadAnyDocProvider_RefusesRedirectToAnotherServer(t *testing.T) {
	var leaked atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Add(1)
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	_, err := newTestReadAnyDocProvider(t, server.URL, "secret").ProcessImage(context.Background(), []byte("%PDF-"), 1)
	assert.ErrorContains(t, err, "refusing redirect")
	assert.Zero(t, leaked.Load())
}

func TestReadAnyDocProvider_URLCredentialsStayOutOfLogsAndErrors(t *testing.T) {
	var logs bytes.Buffer
	previousOut, previousLevel := log.Out, log.GetLevel()
	log.SetOutput(&logs)
	log.SetLevel(logrus.DebugLevel)
	defer func() {
		log.SetOutput(previousOut)
		log.SetLevel(previousLevel)
	}()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	withCredentials := strings.Replace(server.URL, "http://", "http://user:hunter2@", 1)

	provider, err := NewProvider(Config{Provider: "readanydoc", ReadAnyDocURL: withCredentials})
	require.NoError(t, err)
	_, err = provider.ProcessImage(context.Background(), []byte("%PDF-"), 1)
	require.Error(t, err)

	assert.NotEmpty(t, logs.String())
	assert.NotContains(t, logs.String(), "hunter2")
	assert.NotContains(t, err.Error(), "hunter2")

	_, err = NewProvider(Config{Provider: "readanydoc", ReadAnyDocURL: "user:hunter2@host"})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestReadAnyDocProvider_UsernameOnlyURL(t *testing.T) {
	var logs bytes.Buffer
	previousOut, previousLevel := log.Out, log.GetLevel()
	log.SetOutput(&logs)
	log.SetLevel(logrus.DebugLevel)
	defer func() {
		log.SetOutput(previousOut)
		log.SetLevel(previousLevel)
	}()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _, ok := r.BasicAuth()
		assert.True(t, ok, "credentials in the URL are still sent as Basic auth")
		assert.Equal(t, "s3cr3ttoken", user)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	target := strings.Replace(server.URL, "http://", "http://s3cr3ttoken@", 1)
	provider, err := NewProvider(Config{Provider: "readanydoc", ReadAnyDocURL: target})
	require.NoError(t, err)
	_, err = provider.ProcessImage(context.Background(), []byte("%PDF-"), 1)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "s3cr3ttoken")

	// Transport errors include the request URL
	server.Close()
	p := provider.(*ReadAnyDocProvider)
	p.httpClient.RetryMax = 0
	_, err = p.ProcessImage(context.Background(), []byte("%PDF-"), 1)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "s3cr3ttoken")
	assert.NotContains(t, logs.String(), "s3cr3ttoken")
}

func TestReadAnyDocProvider_Warnings(t *testing.T) {
	const noUsable = "read: page 1: reader m gave no usable output"
	tests := []struct {
		name     string
		warnings []string
		wantErr  bool
	}{
		{"model error left a page unread", []string{"read: page 1: m: retry (error: error key is not set)", "read: page 1: m: fallback (error: error key is not set)", noUsable, "read: page 1: empty read"}, true},
		{"error reply with an empty body", []string{"read: page 1: m: retry (empty, error: error provider reported an error; empty no text)", "read: page 1: m: fallback (empty, error: error provider reported an error; empty no text)", noUsable, "read: page 1: empty read"}, true},
		{"refused, and empty from the alternate reader", []string{"read: page 1: alt: fallback (empty: empty no text)", "read: page 1: reader alt gave no usable output", "read: page 1: the model provider declined to return this page's text (content filtering) and no OCR text was available; the page is empty", "read: page 1: empty read"}, true},
		{"blank page after a transient error", []string{"read: page 1: m: retry (error: error timeout)", "read: page 1: m: retry (empty: empty no text)", "read: page 1: m: fallback (empty: empty no text)", noUsable, "read: page 1: empty read"}, false},
		{"reader failed", []string{"read: page 1: reader m failed (boom)", "read: page 1: empty read"}, true},
		{"page refused", []string{"read: page 1: the model provider declined to return this page's text (content filtering) and no OCR text was available; the page is empty", "read: page 1: empty read"}, true},
		{"error on another page that recovered", []string{"read: page 11: m: fallback (error: timeout)", "read: page 1: m: fallback (empty: empty no text)", "read: page 1: empty read"}, false},
		{"recovered by a retry", []string{"read: page 1: m: retry (error: timeout)"}, false},
		{"blank page", []string{"read: page 1: m: retry (empty: empty no text)", "read: page 1: m: fallback (empty: empty no text)", noUsable, "read: page 1: empty read"}, false},
		{"unrelated warning", []string{"ground: page 1: low confidence"}, false},
		{"none", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"file_id":"reducto://abc"}`)
			})
			mux.HandleFunc("POST /parse", func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(map[string]any{
					"result":   map[string]any{"type": "full", "chunks": []map[string]string{{"content": "other pages"}}},
					"warnings": tt.warnings,
				})
			})
			server := httptest.NewServer(mux)
			defer server.Close()

			result, err := newTestReadAnyDocProvider(t, server.URL, "").ProcessImage(context.Background(), []byte("%PDF-"), 0)
			if tt.wantErr {
				assert.ErrorContains(t, err, "could not read every page")
				assert.Nil(t, result)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "other pages", result.Text)
		})
	}
}

func TestReadAnyDocProvider_ResultDownloadRetries(t *testing.T) {
	cutOff := func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", "1000") // more than is sent
		io.WriteString(w, `{"type":"full"`)
	}
	busy := func(w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) }
	good := func(w http.ResponseWriter) {
		io.WriteString(w, `{"type":"full","chunks":[{"content":"long text"}]}`)
	}
	tests := []struct {
		name          string
		responses     []func(http.ResponseWriter) // the last one repeats
		wantDownloads int32
		wantErr       string
	}{
		{"cut off once", []func(http.ResponseWriter){cutOff, good}, 2, ""},
		{"mixed failures", []func(http.ResponseWriter){busy, cutOff, busy, good}, 4, ""},
		{"always cut off", []func(http.ResponseWriter){cutOff}, 4, "error reading response body"},
		{"one budget for all failures", []func(http.ResponseWriter){busy, busy, busy, cutOff, good}, 4, "error reading response body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var parses, downloads atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"file_id":"reducto://abc"}`)
			})
			mux.HandleFunc("POST /parse", func(w http.ResponseWriter, r *http.Request) {
				parses.Add(1)
				io.WriteString(w, `{"result":{"type":"url","url":"http://x/files/r1?token=t"}}`)
			})
			mux.HandleFunc("GET /files/r1", func(w http.ResponseWriter, r *http.Request) {
				n := int(downloads.Add(1))
				tt.responses[min(n, len(tt.responses))-1](w)
			})
			server := httptest.NewServer(mux)
			defer server.Close()

			result, err := newTestReadAnyDocProvider(t, server.URL, "").ProcessImage(context.Background(), []byte("%PDF-"), 0)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
			} else if assert.NoError(t, err) {
				assert.Equal(t, "long text", result.Text)
			}
			assert.Equal(t, tt.wantDownloads, downloads.Load())
			assert.Equal(t, int32(1), parses.Load())
		})
	}
}
