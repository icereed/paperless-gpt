package ocr

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testStructured = `{
 "pages":[
  {"page_idx":0,"blocks":[
   {"type":"header","bbox":[0,0,1,1],"content":"ACME BANK"},
   {"type":"header","bbox":[0,0,1,1],"content":"Gold Card\nJANE EXAMPLE\nAccount Ending 1-23456"},
   {"type":"doc_title","bbox":[0,0,1,1],"level":1,"content":"Statement"},
   {"type":"paragraph_title","bbox":[0,0,1,1],"level":2,"content":"Account Summary"},
   {"type":"paragraph_title","bbox":[0,0,1,1],"content":"No Level"},
   {"type":"text","bbox":[0,0,1,1],"content":"Hello world."},
   {"type":"table","bbox":[0,0,1,1],"content":"| New Balance | $12.00 |\n| --- | --- |","captions":[],"footnotes":[],"image_source":"data:image/jpeg;base64,AAAA"},
   {"type":"image","bbox":[0,0,1,1],"content":"","captions":[],"footnotes":[],"image_source":"data:image/jpeg;base64,/9j/4AAQ"},
   {"type":"chart","bbox":[0,0,1,1],"content":"","captions":[{"bbox":[0,0,1,1],"content":"Asset Mix"}],"footnotes":[{"bbox":[0,0,1,1],"content":"Source: ACME"}],"image_source":"data:image/jpeg;base64,/9j/4AAQ"}
  ]},
  {"page_idx":1,"blocks":[
   {"type":"table","bbox":[0,0,1,1],"content":"<table><tr><td colspan=\"2\">Pay In Full</td></tr><tr><td>01/05/26</td><td>JOE&#x27;S HARDWARE &amp; GARDEN</td><td>$9.96</td></tr><tr><td><img src=\"data:image/jpeg;base64,/9j/4AAQ\"></td><td>Care 1-800-555-0100</td></tr></table>","image_source":"data:image/jpeg;base64,AAAA"},
   {"type":"text","bbox":[0,0,1,1],"content":"inline ![x](data:image/png;base64,iVBOR) text <img src=\"data:image/png;base64,zzzz\"> end"},
   {"type":"aside_text","bbox":[0,0,1,1],"content":"ACI-1 12/31/22"},
   {"type":"mystery_type","bbox":[0,0,1,1],"content":"unknown content"},
   {"type":"index","bbox":[0,0,1,1],"content":"- 1a Total 58.10"},
   {"type":"ref_text","bbox":[0,0,1,1],"content":"[1] Ref"},
   {"type":"footer","bbox":[0,0,1,1],"content":"Continued on reverse"},
   {"type":"page_number","bbox":[0,0,1,1],"content":"p. 2/2"}
  ]}
 ],
 "metadata":{"file_suffix":"pdf"},"is_full_document":true}`

// mineruResultZip builds a result archive laid out like MinerU's
// output_formats ["default"] result.zip, with structured as
// structured_content.json.
func mineruResultZip(t *testing.T, structured string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range []struct{ name, body string }{
		{"markdown.md", "# Statement\n"},
		{"middle_json.json", `{"pdf_info":[]}`},
		{mineruResultEntry, structured},
		{"images/", ""},
	} {
		w, err := zw.Create(e.name)
		require.NoError(t, err)
		_, err = io.WriteString(w, e.body)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// fakeMinerU emulates the Tasks API of a MinerU 4.1+ server for one task,
// task_1, holding one file, file_1.
type fakeMinerU struct {
	t   *testing.T
	srv *httptest.Server

	mu            sync.Mutex
	noUpload      bool // create answers with a file that is already pending, without an upload link
	relativeURL   bool
	uploadHost    string // if set, the upload url points at this base
	taskStatuses  []string
	fileStatus    string
	fileError     string
	redirectTo    string // download redirect target (full URL)
	structured    string
	result        []byte // if set, the download body instead of a zip of structured
	pollCount     int
	tasksCreated  int
	createBody    map[string]interface{}
	createHeader  http.Header
	putBody       []byte
	putHeaders    http.Header
	authSeen      map[string]string // "METHOD path" -> Authorization
	failCreate    bool
	uploadStatus  int // response code for the upload PUT; 0 means 200
	downloadAuthR string
	onPoll        func()      // called (without f.mu held) before each poll is answered
	cancelCount   int         // POST /v1/tasks/task_1/cancel requests received
	cancelStatus  int         // response code for cancel; 0 means 200
	pollErrors    map[int]int // poll index -> HTTP status to answer with instead
}

// counts returns the poll and cancel counters under the lock.
func (f *fakeMinerU) counts() (polls, cancels int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pollCount, f.cancelCount
}

func newFakeMinerU(t *testing.T) *fakeMinerU {
	f := &fakeMinerU{t: t, taskStatuses: []string{"pending", "running", "completed"}, fileStatus: "completed",
		structured: testStructured, authSeen: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMinerU) writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeMinerU) resultBody() []byte {
	if f.result != nil {
		return f.result
	}
	return mineruResultZip(f.t, f.structured)
}

func (f *fakeMinerU) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/v1/tasks/task_1" {
		f.mu.Lock()
		hook := f.onPoll
		f.mu.Unlock()
		if hook != nil {
			hook()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.authSeen[r.Method+" "+r.URL.Path] = r.Header.Get("Authorization")
	p := r.URL.Path
	// Like MinerU, build the URLs it hands out from the request's own host,
	// so a proxy in front of the fake also sees the upload and download.
	base := "http://" + r.Host
	switch {
	case r.Method == http.MethodPost && p == "/v1/tasks":
		f.tasksCreated++
		f.createHeader = r.Header.Clone()
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.createBody = body
		if f.failCreate {
			f.writeJSON(w, 401, map[string]interface{}{"error": map[string]interface{}{"code": "unauthorized", "message": "bad key", "param": nil}})
			return
		}
		file := map[string]interface{}{"file_id": "file_1", "file_name": "document.pdf", "status": "waiting-file"}
		if f.noUpload {
			file["status"] = "pending"
		} else {
			uploadURL := base + "/v1/tasks/task_1/uploads/file_1"
			if f.relativeURL {
				uploadURL = "/v1/tasks/task_1/uploads/file_1"
			}
			if f.uploadHost != "" {
				uploadURL = f.uploadHost + "/v1/tasks/task_1/uploads/file_1"
			}
			file["upload"] = map[string]interface{}{"url": uploadURL,
				"headers": map[string]string{"Content-Type": "application/octet-stream", "X-Test": "yes"}, "expires_at": 1893456000}
		}
		f.writeJSON(w, 202, map[string]interface{}{"task_id": "task_1", "status": "waiting-file", "files": []interface{}{file}})
	case r.Method == http.MethodPut && p == "/v1/tasks/task_1/uploads/file_1":
		f.putBody, _ = io.ReadAll(r.Body)
		f.putHeaders = r.Header.Clone()
		if f.uploadStatus != 0 && f.uploadStatus != 200 {
			f.writeJSON(w, f.uploadStatus, map[string]interface{}{"error": map[string]interface{}{"code": "upload_rejected", "message": "nope"}})
			return
		}
		f.writeJSON(w, 200, map[string]interface{}{"task_id": "task_1", "file_id": "file_1", "status": "pending"})
	case r.Method == http.MethodPost && p == "/v1/tasks/task_1/cancel":
		f.cancelCount++
		if f.cancelStatus != 0 && f.cancelStatus != 200 {
			f.writeJSON(w, f.cancelStatus, map[string]interface{}{"error": map[string]interface{}{"code": "cancel_failed", "message": "nope"}})
			return
		}
		f.writeJSON(w, 200, map[string]interface{}{"task_id": "task_1", "status": "canceled", "finished_at": "2026-01-01T00:00:00Z",
			"files": []interface{}{map[string]interface{}{"file_id": "file_1", "file_name": "document.pdf", "status": "canceled"}}})
	case r.Method == http.MethodGet && p == "/v1/tasks/task_1":
		if code, ok := f.pollErrors[f.pollCount]; ok {
			f.pollCount++
			f.writeJSON(w, code, map[string]interface{}{"error": map[string]interface{}{"code": "poll_error", "message": http.StatusText(code)}})
			return
		}
		idx := f.pollCount
		if idx >= len(f.taskStatuses) {
			idx = len(f.taskStatuses) - 1
		}
		f.pollCount++
		st := f.taskStatuses[idx]
		file := map[string]interface{}{"file_id": "file_1", "file_name": "document.pdf", "status": st}
		if st != "waiting-file" && st != "pending" && st != "running" {
			file["status"] = f.fileStatus
			if f.fileStatus == "completed" {
				file["result_url"] = base + "/v1/files/file_1/content"
				file["parse"] = map[string]interface{}{"tier": "standard", "duration_ms": 12}
			}
			if f.fileError != "" {
				file["error"] = map[string]interface{}{"code": "parse_failed", "message": f.fileError}
			}
		}
		f.writeJSON(w, 200, map[string]interface{}{"task_id": "task_1", "status": st, "created_at": "2026-01-01T00:00:00Z",
			"output_formats": []string{"default"}, "progress": map[string]int{"completed": 0, "failed": 0, "total": 1},
			"files": []interface{}{file}})
	case r.Method == http.MethodGet && p == "/v1/files/file_1/content":
		if f.redirectTo != "" {
			http.Redirect(w, r, f.redirectTo, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(f.resultBody())
	case r.Method == http.MethodGet && p == "/blob/final":
		f.downloadAuthR = r.Header.Get("Authorization")
		_, _ = w.Write(f.resultBody())
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeMinerU) provider(key string) *MinerUProvider {
	p, err := newMinerUProvider(Config{MinerUURL: f.srv.URL, MinerUAPIKey: key})
	require.NoError(f.t, err)
	p.pollInterval = 5 * time.Millisecond
	p.retryWait = time.Millisecond
	return p
}

var testPDF = []byte("%PDF-1.4 synthetic")

func TestMinerU_FullFlow(t *testing.T) {
	f := newFakeMinerU(t)
	res, err := f.provider("sekret").ProcessImage(context.Background(), testPDF, 0)
	require.NoError(t, err)

	assert.Nil(t, res.HOCRPage)
	assert.Equal(t, "mineru", res.Metadata["provider"])
	assert.Equal(t, "standard", res.Metadata["tier"])
	assert.Equal(t, "task_1", res.Metadata["task_id"])
	assert.Equal(t, "2", res.Metadata["page_count"])

	// The task body carries the options and a manifest of the one file.
	assert.Equal(t, "application/json", f.createHeader.Get("Content-Type"))
	assert.Equal(t, "standard", f.createBody["tier"])
	assert.Equal(t, []interface{}{"default"}, f.createBody["output_formats"])
	files := f.createBody["files"].([]interface{})
	require.Len(t, files, 1)
	file := files[0].(map[string]interface{})
	assert.Equal(t, "document.pdf", file["file_name"])
	assert.EqualValues(t, len(testPDF), file["bytes"])
	sum := sha256.Sum256(testPDF)
	assert.Equal(t, hex.EncodeToString(sum[:]), file["sha256sum"])
	// The server forbids unknown fields at both levels.
	assert.Len(t, file, 3)
	assert.Len(t, f.createBody, 3)

	assert.Equal(t, testPDF, f.putBody)
	assert.Equal(t, "application/octet-stream", f.putHeaders.Get("Content-Type"))
	assert.Equal(t, "yes", f.putHeaders.Get("X-Test"))

	assert.Equal(t, 3, f.pollCount)
	assert.Equal(t, 1, f.tasksCreated)
	assert.Contains(t, res.Text, "Hello world.")
}

func TestMinerU_NoUploadLinkForPendingFile(t *testing.T) {
	f := newFakeMinerU(t)
	f.noUpload = true
	res, err := f.provider("").ProcessImage(context.Background(), testPDF, 0)
	require.NoError(t, err)
	assert.Contains(t, res.Text, "Hello world.")
	assert.Nil(t, f.putBody)
}

func TestMinerU_BearerAuth(t *testing.T) {
	f := newFakeMinerU(t)
	_, err := f.provider("sekret").ProcessImage(context.Background(), testPDF, 0)
	require.NoError(t, err)
	for k, v := range f.authSeen {
		assert.Equal(t, "Bearer sekret", v, k)
	}
	// Create, upload, poll and download.
	assert.Len(t, f.authSeen, 4)

	f2 := newFakeMinerU(t)
	_, err = f2.provider("").ProcessImage(context.Background(), testPDF, 0)
	require.NoError(t, err)
	for k, v := range f2.authSeen {
		assert.Equal(t, "", v, k)
	}
}

func TestMinerU_NoKeyToOtherOrigin(t *testing.T) {
	var gotAuth, gotBody string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(200)
	}))
	defer other.Close()

	f := newFakeMinerU(t)
	f.uploadHost = other.URL
	_, err := f.provider("sekret").ProcessImage(context.Background(), testPDF, 0)
	require.NoError(t, err)
	assert.Equal(t, "", gotAuth)
	assert.Equal(t, string(testPDF), gotBody)
	assert.Equal(t, "Bearer sekret", f.authSeen["GET /v1/tasks/task_1"])
}

func TestMinerU_RelativeUploadURL(t *testing.T) {
	f := newFakeMinerU(t)
	f.relativeURL = true
	_, err := f.provider("sekret").ProcessImage(context.Background(), testPDF, 0)
	require.NoError(t, err)
	assert.Equal(t, testPDF, f.putBody)
	assert.Equal(t, "Bearer sekret", f.authSeen["PUT /v1/tasks/task_1/uploads/file_1"])
}

func TestMinerU_TaskFailed(t *testing.T) {
	f := newFakeMinerU(t)
	f.taskStatuses = []string{"running", "failed"}
	f.fileStatus = "failed"
	f.fileError = "corrupt pdf xref"
	_, err := f.provider("").ProcessImage(context.Background(), testPDF, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed")
	assert.Contains(t, err.Error(), "corrupt pdf xref")
	assert.Contains(t, err.Error(), "parse_failed")
}

func TestMinerU_FileErrorOnCompletedTask(t *testing.T) {
	f := newFakeMinerU(t)
	f.taskStatuses = []string{"completed"}
	f.fileStatus = "failed"
	f.fileError = "bad page"
	_, err := f.provider("").ProcessImage(context.Background(), testPDF, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad page")
}

func TestMinerU_PartialAndCanceled(t *testing.T) {
	for _, st := range []string{"partial", "canceled"} {
		f := newFakeMinerU(t)
		f.taskStatuses = []string{st}
		f.fileStatus = "failed"
		_, err := f.provider("").ProcessImage(context.Background(), testPDF, 0)
		require.Error(t, err, st)
		assert.Contains(t, err.Error(), st)
	}
}

func TestMinerU_CreateErrorSurfaced(t *testing.T) {
	f := newFakeMinerU(t)
	f.failCreate = true
	_, err := f.provider("").ProcessImage(context.Background(), testPDF, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create task")
	assert.Contains(t, err.Error(), "401")
	assert.Contains(t, err.Error(), "unauthorized: bad key")
	assert.Equal(t, 1, f.tasksCreated, "task creation is never retried")
	assert.Nil(t, f.putBody)
}

func TestMinerU_StringErrorBody(t *testing.T) {
	assert.Equal(t, "boom", describeMinerUError([]byte(`{"error":"boom"}`)))
	assert.Equal(t, "c: m", describeMinerUError([]byte(`{"error":{"code":"c","message":"m","param":null}}`)))
}

func TestMinerU_Timeout(t *testing.T) {
	f := newFakeMinerU(t)
	f.taskStatuses = []string{"running"}
	p := f.provider("")
	p.timeout = 100 * time.Millisecond
	start := time.Now()
	_, err := p.ProcessImage(context.Background(), testPDF, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "deadline exceeded")
	assert.Less(t, time.Since(start), 3*time.Second)
}

func TestMinerU_ContextCancel(t *testing.T) {
	f := newFakeMinerU(t)
	f.taskStatuses = []string{"running"}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_, err := f.provider("").ProcessImage(ctx, testPDF, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "canceled")
}

func TestMinerU_ImageFileName(t *testing.T) {
	cases := []struct {
		name, file string
		data       []byte
	}{
		{"jpeg", "page.jpg", []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2}},
		{"png", "page.png", []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A}},
		{"pdf", "document.pdf", testPDF},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeMinerU(t)
			_, err := f.provider("").ProcessImage(context.Background(), c.data, 1)
			require.NoError(t, err)
			file := f.createBody["files"].([]interface{})[0].(map[string]interface{})
			assert.Equal(t, c.file, file["file_name"])
			assert.EqualValues(t, len(c.data), file["bytes"])
			assert.Equal(t, c.data, f.putBody)
		})
	}
}

func TestMinerU_DownloadRedirect(t *testing.T) {
	var otherAuth string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherAuth = r.Header.Get("Authorization")
		_, _ = w.Write(mineruResultZip(t, testStructured))
	}))
	defer other.Close()

	// Same-origin redirect keeps the key.
	f := newFakeMinerU(t)
	f.redirectTo = "/blob/final"
	res, err := f.provider("sekret").ProcessImage(context.Background(), testPDF, 0)
	require.NoError(t, err)
	assert.Contains(t, res.Text, "Hello world.")
	assert.Equal(t, "Bearer sekret", f.downloadAuthR)

	// Cross-origin redirect (different port on the same host) drops it.
	f2 := newFakeMinerU(t)
	f2.redirectTo = other.URL + "/blob"
	res, err = f2.provider("sekret").ProcessImage(context.Background(), testPDF, 0)
	require.NoError(t, err)
	assert.Contains(t, res.Text, "Hello world.")
	assert.Equal(t, "", otherAuth)
}

func TestMinerU_DecodeError(t *testing.T) {
	f := newFakeMinerU(t)
	f.structured = "not json"
	_, err := f.provider("").ProcessImage(context.Background(), testPDF, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "decode")
}

func TestMinerU_ResultNotZip(t *testing.T) {
	f := newFakeMinerU(t)
	// A 4.0-style raw structured_content body is no longer accepted.
	f.result = []byte(testStructured)
	_, err := f.provider("").ProcessImage(context.Background(), testPDF, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a zip archive")
}

func TestMinerU_ResultZipWithoutStructuredContent(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("document.html")
	require.NoError(t, err)
	_, _ = io.WriteString(w, "<html></html>")
	// A nested copy must not be mistaken for the root entry.
	w, err = zw.Create("nested/" + mineruResultEntry)
	require.NoError(t, err)
	_, _ = io.WriteString(w, testStructured)
	require.NoError(t, zw.Close())

	f := newFakeMinerU(t)
	f.result = buf.Bytes()
	_, err = f.provider("").ProcessImage(context.Background(), testPDF, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "has no structured_content.json")
}

func TestMinerU_ReadResultLimit(t *testing.T) {
	archive := mineruResultZip(t, testStructured)
	n := int64(len(testStructured))

	got, err := readMinerUResult(archive, n)
	require.NoError(t, err)
	assert.Equal(t, testStructured, string(got))

	// The limit applies to the uncompressed entry, so a small, highly
	// compressed archive cannot expand without bound.
	_, err = readMinerUResult(archive, n-1)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds")
}

func TestMinerU_TextAssembly(t *testing.T) {
	text, pages, err := assembleMinerUText([]byte(testStructured))
	require.NoError(t, err)
	assert.Equal(t, 2, pages)

	for _, want := range []string{
		"ACME BANK", "Gold Card\nJANE EXAMPLE\nAccount Ending 1-23456",
		"# Statement", "## Account Summary", "## No Level",
		"Hello world.", "| New Balance | $12.00 |\n| --- | --- |",
		"Asset Mix", "Source: ACME",
		"| Pay In Full |",
		"| 01/05/26 | JOE'S HARDWARE & GARDEN | $9.96 |",
		"|  | Care 1-800-555-0100 |",
		"inline  text  end",
		"ACI-1 12/31/22", "unknown content", "- 1a Total 58.10", "[1] Ref",
		"Continued on reverse", "p. 2/2",
	} {
		assert.Contains(t, text, want)
	}
	assert.NotContains(t, text, "data:")
	assert.NotContains(t, text, "<img")
	assert.NotContains(t, text, "base64")
	assert.NotContains(t, text, "<table")
	assert.NotContains(t, text, "&#x27;")
	assert.NotContains(t, text, "\n\n\n")

	// Ordering: page 1 content precedes page 2 content; blocks separated by blank lines.
	assert.Less(t, strings.Index(text, "ACME BANK"), strings.Index(text, "Hello world."))
	assert.Less(t, strings.Index(text, "Asset Mix"), strings.Index(text, "Pay In Full"))
	assert.Contains(t, text, "# Statement\n\n## Account Summary")
}

func TestMinerU_HTMLTableMalformed(t *testing.T) {
	got := htmlTableToRows(`<table><tr><td>a<td>b &amp; c<tr><td>d`)
	assert.Equal(t, "| a | b & c |\n| d |", got)
	assert.NotPanics(t, func() { htmlTableToRows(`<tr><td><b>x`) })
}

func TestNewProvider_MinerU(t *testing.T) {
	_, err := NewProvider(Config{Provider: "mineru"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "MINERU_URL")

	p, err := NewProvider(Config{Provider: "mineru", MinerUURL: "http://mineru-host:8000/v1/"})
	require.NoError(t, err)
	mp, ok := p.(*MinerUProvider)
	require.True(t, ok)
	assert.Equal(t, "http://mineru-host:8000", mp.baseURL)
	assert.Equal(t, "standard", mp.tier)
	assert.Equal(t, 600*time.Second, mp.timeout)

	p, err = NewProvider(Config{Provider: "mineru", MinerUURL: "http://h:1/", MinerUTier: "Advanced", MinerUTimeout: 30})
	require.NoError(t, err)
	assert.Equal(t, "advanced", p.(*MinerUProvider).tier)
	assert.Equal(t, 30*time.Second, p.(*MinerUProvider).timeout)

	_, err = NewProvider(Config{Provider: "mineru", MinerUURL: "http://h:1", MinerUTier: "ultra"})
	require.Error(t, err)
}

func TestMinerU_SameOrigin(t *testing.T) {
	f := func(a, b string) bool {
		u := mustURL(t, a)
		return sameOrigin(u, b)
	}
	assert.True(t, f("http://h/x", "http://h:80"))
	assert.True(t, f("https://H:443/x", "https://h"))
	assert.False(t, f("http://h:81/x", "http://h"))
	assert.False(t, f("https://h/x", "http://h"))
	assert.False(t, f("http://other/x", "http://h"))
}

func mustURL(t *testing.T, s string) *url.URL {
	u, err := url.Parse(s)
	require.NoError(t, err)
	return u
}
