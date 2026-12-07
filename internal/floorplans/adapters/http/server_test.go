package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	contract "github.com/weaveplatform/spaceweave/api"
	"github.com/weaveplatform/spaceweave/internal/floorplans/adapters/localimport/catalog"
	"github.com/weaveplatform/spaceweave/internal/floorplans/processing/convert"
)

type fixture struct {
	t     *testing.T
	srv   *Server
	store *catalog.Store
	h     http.Handler
	wakes atomic.Int32
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, err := catalog.Open(filepath.Join(t.TempDir(), "generated"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, store: store}
	f.srv = &Server{
		Store: store,
		Info: Info{
			Version: "v1", Model: "claude-opus-5-5", MaxUSD: 15,
			Storage: StorageInfo{Backend: "gcs", SignedURLs: true},
		},
		Wake: func() { f.wakes.Add(1) },
	}
	f.h = f.srv.Handler()
	return f
}

func (f *fixture) do(r *http.Request) *httptest.ResponseRecorder {
	f.t.Helper()
	if r.Host == "" || r.Host == "example.com" {
		r.Host = "localhost:8000"
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func (f *fixture) post(path, contentType string, body io.Reader) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, body)
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	r.Header.Set(RequestHeader, "1")
	return f.do(r)
}

func pngBytes(t *testing.T, w, h int, mark uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	img.Pix[0] = mark
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// form builds a multipart body with one file field.
func form(t *testing.T, field, name string, data []byte) (string, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("comment", "ignored"); err != nil {
		t.Fatal(err)
	}
	fw, err := mw.CreateFormFile(field, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return mw.FormDataContentType(), &buf
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	return v
}

func errorOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	return decode[map[string]string](t, w)["error"]
}

func TestUnitInfoAndUnknownAPI(t *testing.T) {
	f := newFixture(t)
	w := f.do(httptest.NewRequest(http.MethodGet, "/api/info", nil))
	info := decode[Info](t, w)
	if w.Code != 200 || info.Model != "claude-opus-5-5" || info.MaxUSD != 15 ||
		info.MaxUploadBytes != DefaultMaxUpload {
		t.Fatalf("%d %+v", w.Code, info)
	}
	// The page builds its picker and pre-upload check from this list.
	if !reflect.DeepEqual(info.Formats, convert.Formats) {
		t.Fatalf("formats %+v", info.Formats)
	}
	if info.Storage != (StorageInfo{Backend: "gcs", SignedURLs: true}) {
		t.Fatalf("storage %+v", info.Storage)
	}
	// Info is written by hand rather than generated, so check it still
	// answers the contract.
	doc, err := openapi3.NewLoader().LoadFromData(contract.Product)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Components.Schemas["Info"].Value.VisitJSON(decode[map[string]any](t, w)); err != nil {
		t.Fatal(err)
	}
	if w := f.do(
		httptest.NewRequest(http.MethodGet, "/api/nope", nil),
	); w.Code != 404 ||
		errorOf(t, w) != "no such API" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestUnitUpload(t *testing.T) {
	f := newFixture(t)
	ct, body := form(t, "image", "Studio Plan.png", pngBytes(t, 20, 10, 0))
	w := f.post("/api/plans", ct, body)
	got := decode[uploadReply](t, w)
	if w.Code != http.StatusCreated || got.Duplicate || got.Plan.Status != catalog.Queued ||
		got.Plan.Title != "Studio Plan" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if f.wakes.Load() != 1 {
		t.Fatal("the worker wasn't woken")
	}
	if _, err := os.Stat(
		filepath.Join(f.store.PlanDir(got.Plan.ID), "source.png"),
	); err != nil {
		t.Fatal(err)
	}

	ct, body = form(t, "image", "renamed.png", pngBytes(t, 20, 10, 0))
	w = f.post("/api/plans", ct, body)
	again := decode[uploadReply](t, w)
	if w.Code != 200 || !again.Duplicate || again.Plan.ID != got.Plan.ID || f.wakes.Load() != 1 {
		t.Fatalf("the same image again: %d %s", w.Code, w.Body)
	}
}

// A PNG header claiming a huge image: cheap to send, ruinous to decode.
func hugePNG() []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], 20000)
	binary.BigEndian.PutUint32(ihdr[4:], 20000)
	ihdr[8], ihdr[9] = 8, 0 // 8-bit greyscale
	chunk := append([]byte("IHDR"), ihdr...)
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	_ = binary.Write(&b, binary.BigEndian, uint32(len(ihdr)))
	b.Write(chunk)
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	return b.Bytes()
}

func TestUnitUploadRejections(t *testing.T) {
	f := newFixture(t)
	f.srv.MaxUpload = 4096
	ok := pngBytes(t, 4, 4, 1)
	cases := []struct {
		name  string
		field string
		file  string
		data  []byte
		code  int
		want  string
	}{
		{"wrong field", "file", "a.png", ok, 400, "no image field"},
		{"extension", "image", "notes.txt", []byte("hello"), 415, ".txt files aren't supported"},
		{"misnamed", "image", "notes.txt", ok, 422, "Rename it to end in .png"},
		{"dotfile", "image", ".png", ok, 400, "needs a name"},
		{"not an image", "image", "a.png", []byte("hello"), 422, "doesn't look like a PNG"},
		{"pdf", "image", "plan.pdf", []byte("%PDF-1.7\n"), 415, "PDF files aren't supported"},
		{
			"dwg 2007",
			"image",
			"plan.dwg",
			[]byte("AC1021\x00\x00"),
			415,
			"This DWG is AutoCAD 2007 format, which isn't supported",
		},
		{
			"gif",
			"image",
			"a.png",
			[]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"),
			422,
			"GIF files aren't supported",
		},
		{"damaged", "image", "a.png", []byte("\x89PNG\r\n\x1a\nbroken"), 422, "damaged"},
		{"too many pixels", "image", "a.png", hugePNG(), 422, "limit is 100 megapixels"},
		{"too big", "image", "a.png", bytes.Repeat([]byte{0}, 8192), 413, "upload limit"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ct, body := form(t, c.field, c.file, c.data)
			w := f.post("/api/plans", ct, body)
			if w.Code != c.code || !strings.Contains(errorOf(t, w), c.want) {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
	if w := f.post("/api/plans", "application/json", strings.NewReader("{}")); w.Code != 400 {
		t.Fatalf("not multipart: %d", w.Code)
	}
	ct, body := form(t, "image", "a.png", ok)
	cut := body.Bytes()[:body.Len()-60] // the client went away mid-file
	if w := f.post("/api/plans", ct, bytes.NewReader(cut)); w.Code != 400 {
		t.Fatalf("truncated upload: %d %s", w.Code, w.Body)
	}
	if w := f.post(
		"/api/plans",
		"multipart/form-data; boundary=x",
		strings.NewReader("--x\r\nbroken"),
	); w.Code != 400 {
		t.Fatalf("malformed form: %d %s", w.Code, w.Body)
	}
	if c, _ := f.store.Load(); len(c.Plans) != 0 || f.wakes.Load() != 0 {
		t.Fatal("a rejected upload was queued")
	}
}

func TestUnitUploadServerErrors(t *testing.T) {
	f := newFixture(t)
	missing := filepath.Join(t.TempDir(), "absent")
	t.Setenv("TMPDIR", missing)
	t.Setenv("TMP", missing)
	t.Setenv("TEMP", missing)
	ct, body := form(t, "image", "a.png", pngBytes(t, 4, 4, 2))
	if w := f.post("/api/plans", ct, body); w.Code != 500 {
		t.Fatalf("no temp dir: %d %s", w.Code, w.Body)
	}
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TMP", os.Getenv("TMPDIR"))
	t.Setenv("TEMP", os.Getenv("TMPDIR"))
	if err := os.WriteFile(
		filepath.Join(f.store.Dir, "catalog.json"),
		[]byte("{"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	ct, body = form(t, "image", "a.png", pngBytes(t, 4, 4, 3))
	if w := f.post("/api/plans", ct, body); w.Code != 500 {
		t.Fatalf("unreadable catalogue: %d %s", w.Code, w.Body)
	}
}

func TestUnitRequestsFromOtherPagesAreRefused(t *testing.T) {
	f := newFixture(t)
	ct, body := form(t, "image", "a.png", pngBytes(t, 4, 4, 0))
	r := httptest.NewRequest(http.MethodPost, "/api/plans", body)
	r.Header.Set("Content-Type", ct)
	if w := f.do(r); w.Code != 403 || !strings.Contains(errorOf(t, w), RequestHeader) {
		t.Fatalf("a plain form post: %d %s", w.Code, w.Body)
	}
	for origin, code := range map[string]int{"http://evil.example": 403, "::bad": 403, "http://localhost:8000": 201} {
		ct, body := form(t, "image", "a.png", pngBytes(t, 4, 4, uint8(len(origin))))
		r := httptest.NewRequest(http.MethodPost, "/api/plans", body)
		r.Header.Set("Content-Type", ct)
		r.Header.Set(RequestHeader, "1")
		r.Header.Set("Origin", origin)
		if w := f.do(r); w.Code != code {
			t.Errorf("Origin %s: %d %s", origin, w.Code, w.Body)
		}
	}
}

func TestUnitReview(t *testing.T) {
	f := newFixture(t)
	f.srv.Wake, f.srv.Log = nil, nil // optional
	f.h = f.srv.Handler()
	store := f.store
	src := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(src, pngBytes(t, 4, 4, 0), 0o600); err != nil {
		t.Fatal(err)
	}
	e, _, err := store.Ingest(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []catalog.Status{catalog.Tracing, catalog.Draft} {
		if err := store.Transition(t.Context(), e.ID, s, nil); err != nil {
			t.Fatal(err)
		}
	}
	act := func(action, body string) *httptest.ResponseRecorder {
		return f.post("/api/plans/"+e.ID+"/"+action, "application/json", strings.NewReader(body))
	}
	w := act("approve", "")
	if got := decode[reviewReply](
		t,
		w,
	); w.Code != 200 || got.Was != catalog.Draft ||
		got.Plan.Status != catalog.Approved {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if w := act("approve", ""); w.Code != 409 {
		t.Fatalf("approving twice: %d %s", w.Code, w.Body)
	}
	if w := act("reject", "{"); w.Code != 400 {
		t.Fatalf("bad JSON: %d", w.Code)
	}
	w = act("reject", `{"note": "  The kitchen is missing  "}`)
	if got := decode[reviewReply](
		t,
		w,
	); w.Code != 200 || got.Plan.Status != catalog.Queued ||
		got.Plan.Note != "The kitchen is missing" {
		t.Fatalf("reject: %d %s", w.Code, w.Body)
	}
	if w := act("retry", ""); w.Code != 409 {
		t.Fatalf("retrying a queued plan: %d", w.Code)
	}
	if w := act("delete", ""); w.Code != 404 {
		t.Fatalf("unknown action: %d", w.Code)
	}
	if w := f.post(
		"/api/plans/nope/approve",
		"",
		nil,
	); w.Code != 404 ||
		!strings.Contains(errorOf(t, w), "no such plan") {
		t.Fatalf("unknown plan: %d %s", w.Code, w.Body)
	}

	store.LockWait = 10 * time.Millisecond
	lock := filepath.Join(store.Dir, "catalog.lock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if w := act("retry", ""); w.Code != 503 {
		t.Fatalf("locked: %d %s", w.Code, w.Body)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(store.Dir, "catalog.json"),
		[]byte("{"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if w := act("retry", ""); w.Code != 500 {
		t.Fatalf("unreadable catalogue: %d %s", w.Code, w.Body)
	}
}

func TestUnitRejectWakesTheWorker(t *testing.T) {
	f := newFixture(t)
	src := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(src, pngBytes(t, 4, 4, 0), 0o600); err != nil {
		t.Fatal(err)
	}
	e, _, _ := f.store.Ingest(src)
	_ = f.store.Transition(t.Context(), e.ID, catalog.Tracing, nil)
	_ = f.store.Transition(t.Context(), e.ID, catalog.Failed, func(x *catalog.Entry) { x.Error = "boom" })
	w := f.post("/api/plans/"+e.ID+"/retry", "", nil)
	if got := decode[reviewReply](
		t,
		w,
	); w.Code != 200 || got.Plan.Error != "" ||
		f.wakes.Load() != 1 {
		t.Fatalf("%d %s wakes=%d", w.Code, w.Body, f.wakes.Load())
	}
}

func TestUnitUploadDrawing(t *testing.T) {
	for _, c := range []struct{ name, id, head string }{
		{"Office.dxf", "dxf", "  0\nSECTION\n  2\nENTITIES\n  0\nENDSEC\n  0\nEOF\n"},
		{"Office.DWG", "dwg", "AC1032\x00\x00\x00\x00\x00\x00"},
	} {
		t.Run(c.id, func(t *testing.T) {
			f := newFixture(t)
			ct, body := form(t, "image", c.name, []byte(c.head))
			w := f.post("/api/plans", ct, body)
			got := decode[uploadReply](t, w)
			// Accepted on its header alone; whether it draws is the
			// worker's business, so the upload stays fast.
			if w.Code != http.StatusCreated || got.Plan.Format != c.id ||
				got.Plan.Upload != "original."+c.id ||
				got.Plan.Source != "" {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
}
