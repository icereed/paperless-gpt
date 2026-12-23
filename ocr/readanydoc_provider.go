package ocr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/sirupsen/logrus"
)

// ReadAnyDocProvider implements OCR using a self-hosted ReadAnyDoc server
// (https://github.com/arpitpatel25/ReadAnyDoc, `readanydoc serve`).
type ReadAnyDocProvider struct {
	baseURL    string
	apiKey     string
	httpClient *retryablehttp.Client
}

// newReadAnyDocProvider creates a new ReadAnyDoc OCR provider
func newReadAnyDocProvider(config Config) (*ReadAnyDocProvider, error) {
	logger := log.WithField("url", config.ReadAnyDocURL)
	logger.Info("Creating new ReadAnyDoc provider")

	client := retryablehttp.NewClient()
	client.RetryMax = 3
	client.RetryWaitMin = 1 * time.Second
	client.RetryWaitMax = 10 * time.Second
	client.CheckRetry = readAnyDocRetryPolicy
	client.ErrorHandler = retryablehttp.PassthroughErrorHandler
	client.Logger = logger

	return &ReadAnyDocProvider{
		baseURL:    strings.TrimRight(config.ReadAnyDocURL, "/"),
		apiKey:     config.ReadAnyDocAPIKey,
		httpClient: client,
	}, nil
}

// readAnyDocRetryPolicy retries when the server is unreachable or overloaded.
// A plain 500 is not retried: the page has already been sent to the server's
// model by then, and each further attempt could be billed again.
func readAnyDocRetryPolicy(ctx context.Context, resp *http.Response, err error) (bool, error) {
	if err == nil && resp != nil && resp.StatusCode == http.StatusInternalServerError {
		return false, nil
	}
	return retryablehttp.DefaultRetryPolicy(ctx, resp, err)
}

// ProcessImage uploads the page image, single-page PDF or whole PDF to the
// ReadAnyDoc server and returns the parsed Markdown.
func (p *ReadAnyDocProvider) ProcessImage(ctx context.Context, imageContent []byte, pageNumber int) (*OCRResult, error) {
	logger := log.WithFields(logrus.Fields{
		"provider": "readanydoc",
		"url":      p.baseURL,
		"page":     pageNumber,
	})
	logger.Debug("Starting ReadAnyDoc processing")

	fileID, err := p.upload(ctx, imageContent)
	if err != nil {
		logger.WithError(err).Error("Failed to upload to ReadAnyDoc")
		return nil, err
	}

	parsed, err := p.parse(ctx, fileID)
	if err != nil {
		logger.WithError(err).Error("ReadAnyDoc parsing failed")
		return nil, err
	}

	parts := make([]string, 0, len(parsed.Result.Chunks))
	for _, chunk := range parsed.Result.Chunks {
		if text := strings.TrimSpace(chunk.Content); text != "" {
			parts = append(parts, text)
		}
	}
	text := strings.Join(parts, "\n\n")
	if text == "" {
		logger.WithField("job_id", parsed.JobID).Warn("Received empty content from ReadAnyDoc")
	}

	logger.WithField("content_length", len(text)).Info("Successfully processed document with ReadAnyDoc")
	return &OCRResult{
		Text: text,
		Metadata: map[string]string{
			"provider": "readanydoc",
			"job_id":   parsed.JobID,
		},
	}, nil
}

// upload stores the content on the server and returns its file id.
func (p *ReadAnyDocProvider) upload(ctx context.Context, content []byte) (string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", readAnyDocFilename(content))
	if err != nil {
		return "", fmt.Errorf("failed to create form file: %w", err)
	}
	if _, err := part.Write(content); err != nil {
		return "", fmt.Errorf("failed to copy content to form: %w", err)
	}
	if err := writer.Close(); err != nil {
		return "", fmt.Errorf("failed to close multipart writer: %w", err)
	}

	var uploaded struct {
		FileID string `json:"file_id"`
	}
	if err := p.do(ctx, http.MethodPost, p.baseURL+"/upload", writer.FormDataContentType(), body.Bytes(), &uploaded); err != nil {
		return "", fmt.Errorf("error uploading to ReadAnyDoc: %w", err)
	}
	if uploaded.FileID == "" {
		return "", fmt.Errorf("ReadAnyDoc upload returned no file_id")
	}
	return uploaded.FileID, nil
}

// parse runs a synchronous parse of an uploaded file.
func (p *ReadAnyDocProvider) parse(ctx context.Context, fileID string) (*readAnyDocParseResponse, error) {
	reqBody, err := json.Marshal(map[string]any{
		"input":      fileID,
		"formatting": map[string]string{"table_output_format": "md"},
	})
	if err != nil {
		return nil, fmt.Errorf("error encoding ReadAnyDoc request: %w", err)
	}

	var parsed readAnyDocParseResponse
	if err := p.do(ctx, http.MethodPost, p.baseURL+"/parse", "application/json", reqBody, &parsed); err != nil {
		return nil, fmt.Errorf("error parsing with ReadAnyDoc: %w", err)
	}

	// Large results are returned as a link to a file on the same server.
	if parsed.Result.Type == "url" {
		resultURL, err := p.resultURL(parsed.Result.URL)
		if err != nil {
			return nil, err
		}
		parsed.Result = readAnyDocResult{}
		if err := p.do(ctx, http.MethodGet, resultURL, "", nil, &parsed.Result); err != nil {
			return nil, fmt.Errorf("error fetching ReadAnyDoc result: %w", err)
		}
	}
	return &parsed, nil
}

// resultURL rebases a result link onto the configured server address, so it
// works behind a proxy and the API key is never sent to another host.
func (p *ReadAnyDocProvider) resultURL(raw string) (string, error) {
	link, err := url.Parse(raw)
	if err != nil || link.Path == "" {
		return "", fmt.Errorf("invalid ReadAnyDoc result URL")
	}
	idx := strings.LastIndex(link.Path, "/files/")
	if idx < 0 {
		return "", fmt.Errorf("unexpected ReadAnyDoc result URL path: %s", link.Path)
	}
	result := p.baseURL + link.Path[idx:]
	if link.RawQuery != "" {
		result += "?" + link.RawQuery
	}
	return result, nil
}

// do sends a request and decodes the JSON response into out.
func (p *ReadAnyDocProvider) do(ctx context.Context, method, target, contentType string, body []byte, out any) error {
	var rawBody any
	if body != nil {
		rawBody = body
	}
	req, err := retryablehttp.NewRequestWithContext(ctx, method, target, rawBody)
	if err != nil {
		return fmt.Errorf("error creating request: %w", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	if p.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("error sending request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("error reading response body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API returned status %d: %s", resp.StatusCode, string(respBody))
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		return fmt.Errorf("error parsing JSON response: %w", err)
	}
	return nil
}

// readAnyDocFilename picks a name whose extension matches the content, since
// the server uses the extension to tell PDFs from images.
func readAnyDocFilename(content []byte) string {
	switch http.DetectContentType(content) {
	case "application/pdf":
		return "document.pdf"
	case "image/png":
		return "page.png"
	default:
		return "page.jpg"
	}
}

// readAnyDocParseResponse mirrors the parts of the /parse response used here
type readAnyDocParseResponse struct {
	JobID  string           `json:"job_id"`
	Result readAnyDocResult `json:"result"`
}

type readAnyDocResult struct {
	Type   string `json:"type"` // "full", or "url" when the result is too large to inline
	URL    string `json:"url"`
	Chunks []struct {
		Content string `json:"content"`
	} `json:"chunks"`
}
