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
	"regexp"
	"strings"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/sirupsen/logrus"
)

// readAnyDocDefaultTimeout bounds one document or page. It is generous because
// pages typically take 20-50 seconds and whole_pdf mode sends every page at once.
const readAnyDocDefaultTimeout = 30 * time.Minute

// ReadAnyDocProvider implements OCR using a self-hosted ReadAnyDoc server
// (https://github.com/arpitpatel25/ReadAnyDoc, `readanydoc serve`).
type ReadAnyDocProvider struct {
	baseURL   string        // without any user:password@ part
	basicAuth *url.Userinfo // from READANYDOC_URL, nil when it has none
	apiKey    string
	timeout   time.Duration
	// httpClient retries; it is used for uploads and for fetching results.
	httpClient *retryablehttp.Client
	// parseClient never retries: the server may already have started a model
	// run when a request fails, and another attempt could be billed again.
	parseClient *retryablehttp.Client
}

// newReadAnyDocProvider creates a new ReadAnyDoc OCR provider
func newReadAnyDocProvider(config Config) (*ReadAnyDocProvider, error) {
	base, err := url.Parse(config.ReadAnyDocURL)
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") {
		// The value is left out of the error since it may contain credentials
		return nil, fmt.Errorf("invalid READANYDOC_URL: expected http(s)://host[:port]")
	}
	// Requests use a URL without userinfo, so it can never reach logs or errors
	baseURL := strings.TrimRight(readAnyDocLogURL(config.ReadAnyDocURL), "/")
	logger := log.WithField("url", baseURL)
	logger.Info("Creating new ReadAnyDoc provider")

	timeout := readAnyDocDefaultTimeout
	if config.ReadAnyDocTimeout > 0 {
		timeout = time.Duration(config.ReadAnyDocTimeout) * time.Second
	}

	newClient := func(retries int) *retryablehttp.Client {
		client := retryablehttp.NewClient()
		client.RetryMax = retries
		client.RetryWaitMin = 1 * time.Second
		client.RetryWaitMax = 10 * time.Second
		client.CheckRetry = readAnyDocRetryPolicy
		client.ErrorHandler = retryablehttp.PassthroughErrorHandler
		client.Logger = logger
		// Never follow a redirect to another origin, so the API key and the
		// document only ever go to the configured server.
		client.HTTPClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != base.Scheme || req.URL.Host != base.Host {
				return fmt.Errorf("refusing redirect to a different server")
			}
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			return nil
		}
		return client
	}

	return &ReadAnyDocProvider{
		baseURL:     baseURL,
		basicAuth:   base.User,
		apiKey:      config.ReadAnyDocAPIKey,
		timeout:     timeout,
		httpClient:  newClient(3),
		parseClient: newClient(0),
	}, nil
}

// readAnyDocRetryPolicy is the default policy, plus a retry when a response is cut
// off midway, so all kinds of failure share the client's one RetryMax budget.
func readAnyDocRetryPolicy(ctx context.Context, resp *http.Response, err error) (bool, error) {
	retry, checkErr := retryablehttp.DefaultRetryPolicy(ctx, resp, err)
	if retry || checkErr != nil || err != nil || resp == nil {
		return retry, checkErr
	}
	body, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if readErr != nil {
		// Reported to the caller if this was the last attempt
		resp.Body = io.NopCloser(readAnyDocErrReader{readErr})
		return ctx.Err() == nil, ctx.Err()
	}
	return false, nil
}

// readAnyDocErrReader is a response body that could not be read.
type readAnyDocErrReader struct{ err error }

func (r readAnyDocErrReader) Read([]byte) (int, error) { return 0, r.err }

// readAnyDocLogURL returns the URL without any user:password@ part, for logs.
func readAnyDocLogURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid URL)"
	}
	u.User = nil
	return u.String()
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

	// One deadline covers upload, parse and fetching the result
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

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

	if len(parsed.Warnings) > 0 {
		logger.WithField("warnings", parsed.Warnings).Warn("ReadAnyDoc reported warnings")
	}
	if reason := readAnyDocUnreadPage(parsed.Warnings); reason != "" {
		return nil, fmt.Errorf("ReadAnyDoc could not read every page: %s", reason)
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
	if err := p.do(ctx, p.httpClient, http.MethodPost, p.baseURL+"/upload", writer.FormDataContentType(), body.Bytes(), &uploaded); err != nil {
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
	if err := p.do(ctx, p.parseClient, http.MethodPost, p.baseURL+"/parse", "application/json", reqBody, &parsed); err != nil {
		return nil, fmt.Errorf("error parsing with ReadAnyDoc: %w", err)
	}

	// Large results are returned as a link to a file on the same server.
	if parsed.Result.Type == "url" {
		resultURL, err := p.resultURL(parsed.Result.URL)
		if err != nil {
			return nil, err
		}
		parsed.Result = readAnyDocResult{}
		err = p.do(ctx, p.httpClient, http.MethodGet, resultURL, "", nil, &parsed.Result)
		if err != nil {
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
func (p *ReadAnyDocProvider) do(ctx context.Context, client *retryablehttp.Client, method, target, contentType string, body []byte, out any) error {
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
	} else if p.basicAuth != nil {
		password, _ := p.basicAuth.Password()
		req.SetBasicAuth(p.basicAuth.Username(), password)
	}

	resp, err := client.Do(req)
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

var (
	// readAnyDocEmptyRead matches the warning for a page that ended up without text.
	readAnyDocEmptyRead = regexp.MustCompile(`^read: page (\d+): empty read$`)
	// readAnyDocLastAttempt matches the warning for a reader's final attempt and
	// captures its problems, e.g. "empty" or "empty, error". Earlier attempts are
	// logged as "retry" and don't decide the outcome.
	readAnyDocLastAttempt = regexp.MustCompile(`: (?:fallback|give_up) \(([^:)]*)`)
)

// readAnyDocUnreadPage returns the reason if a page has no text because reading
// it failed (model error or refusal), or "" if there is no such page. The server
// answers 200 in that case, so an incomplete document would otherwise be stored.
// A page whose final attempt succeeded but found no text is blank, not failed,
// unless a model refused it.
func readAnyDocUnreadPage(warnings []string) string {
	for _, warning := range warnings {
		m := readAnyDocEmptyRead.FindStringSubmatch(warning)
		if m == nil {
			continue
		}
		prefix := "read: page " + m[1] + ": "
		failure, refusal, blank := "", "", false
		for _, w := range warnings {
			if !strings.HasPrefix(w, prefix) {
				continue
			}
			if last := readAnyDocLastAttempt.FindStringSubmatch(w); last != nil {
				if strings.Contains(last[1], "error") {
					failure = w
				} else if last[1] == "empty" {
					blank = true
				}
			} else if strings.Contains(w, "content filtering") {
				refusal = w
			} else if strings.Contains(w, " failed (") {
				failure = w
			}
		}
		if refusal != "" {
			return refusal
		}
		if failure != "" && !blank {
			return failure
		}
	}
	return ""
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
	JobID    string           `json:"job_id"`
	Result   readAnyDocResult `json:"result"`
	Warnings []string         `json:"warnings"` // "<stage>: <message>", pages count from 0
}

type readAnyDocResult struct {
	Type   string `json:"type"` // "full", or "url" when the result is too large to inline
	URL    string `json:"url"`
	Chunks []struct {
		Content string `json:"content"`
	} `json:"chunks"`
}
