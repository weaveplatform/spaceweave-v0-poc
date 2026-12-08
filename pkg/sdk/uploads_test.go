package sdk

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/weaveplatform/spaceweave/pkg/client/api"
)

func TestUnitMultipartUploads(t *testing.T) {
	router := chi.NewRouter()
	var calls atomic.Int32
	router.Post(APIPrefix+"/floorplans", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		checkMultipart(t, r, "image", "floor.dxf", "drawing bytes", "")
		jsonReply(w, http.StatusCreated, map[string]any{"plan": map[string]any{"id": "uploaded"}, "duplicate": false})
	})
	router.Post(APIPrefix+"/floorplans/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch chi.URLParam(r, "id") {
		case "gone":
			jsonReply(w, http.StatusNotFound, map[string]any{})
		case "odd":
			w.WriteHeader(http.StatusAccepted)
		default:
			checkMultipart(t, r, "file", "spaces.dxf", "space bytes", "spaces")
			jsonReply(w, http.StatusOK, map[string]any{"plan": map[string]any{"id": "uploaded"}, "duplicate": true})
		}
	})
	c := clientFor(t, router)
	result, err := c.UploadFloorplan(t.Context(), `C:\drawings\floor.dxf`, strings.NewReader("drawing bytes"))
	if err != nil || result.Plan.Id != "uploaded" || result.Duplicate {
		t.Fatalf("upload=%+v err=%v", result, err)
	}
	result, err = c.AttachFile(t.Context(), "uploaded", "spaces.dxf", api.AttachFloorplanFileMultipartBodyRoleSpaces, strings.NewReader("space bytes"))
	if err != nil || !result.Duplicate {
		t.Fatalf("attachment=%+v err=%v", result, err)
	}
	if _, err := c.AttachFile(t.Context(), "gone", "a.dxf", "reference", strings.NewReader("x")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing plan=%v", err)
	}
	if _, err := c.AttachFile(t.Context(), "odd", "a.dxf", "reference", strings.NewReader("x")); !errors.Is(err, ErrNoResponse) {
		t.Fatalf("no reply=%v", err)
	}
	calls.Store(0)
	for name, source := range map[string]io.Reader{"floor.dxf": nil, "": strings.NewReader("x"), "a\nb": strings.NewReader("x")} {
		if _, err := c.UploadFloorplan(t.Context(), name, source); !errors.Is(err, ErrInput) {
			t.Fatalf("%q: %v", name, err)
		}
	}
	if _, err := c.AttachFile(t.Context(), "uploaded", "spaces.dxf", "architecture", strings.NewReader("x")); !errors.Is(err, ErrInput) {
		t.Fatalf("invalid role=%v", err)
	}
	if _, err := c.AttachFile(t.Context(), "uploaded", "", "spaces", strings.NewReader("x")); !errors.Is(err, ErrInput) {
		t.Fatalf("no name=%v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid inputs reached server: %d", calls.Load())
	}
	unreachable, err := New("http://spaceweave.invalid", WithHTTPClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	})}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unreachable.UploadFloorplan(t.Context(), "a.dxf", strings.NewReader("x")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("transport=%v", err)
	}
	if _, err := unreachable.AttachFile(t.Context(), "p", "a.dxf", "spaces", strings.NewReader("x")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("transport=%v", err)
	}
	if _, err := unreachable.PutLogo(t.Context(), "v1", LogoIcon, strings.NewReader("png")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("transport=%v", err)
	}
}

func checkMultipart(t *testing.T, r *http.Request, field, filename, contents, role string) {
	t.Helper()
	reader, err := r.MultipartReader()
	if err != nil {
		t.Error(err)
		return
	}
	found := false
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Error(err)
			return
		}
		body, err := io.ReadAll(part)
		if err != nil {
			t.Error(err)
		}
		if part.FormName() == "role" {
			if string(body) != role {
				t.Errorf("role=%s", body)
			}
			continue
		}
		found = true
		if part.FormName() != field || part.FileName() != filename || string(body) != contents {
			t.Errorf("part=%s filename=%s body=%q", part.FormName(), part.FileName(), body)
		}
	}
	if !found {
		t.Error("file part absent")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestUnitPutLogo(t *testing.T) {
	router := chi.NewRouter()
	router.Put(OperatorPrefix+"/branding/logos/{kind}", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Query().Get("basedOn") == "stale":
			jsonReply(w, http.StatusConflict, map[string]any{"title": "Conflict"})
		case r.URL.Query().Get("basedOn") == "odd":
			w.WriteHeader(http.StatusOK)
		case string(body) != "png" || r.Header.Get("Content-Type") != "application/octet-stream" || chi.URLParam(r, "kind") != "icon":
			t.Errorf("logo %q %s", body, r.Header.Get("Content-Type"))
		default:
			jsonReply(w, http.StatusOK, map[string]any{"version": "v2"})
		}
	})
	c := clientFor(t, router)
	if b, err := c.PutLogo(t.Context(), "v1", LogoIcon, strings.NewReader("png")); err != nil || b == nil {
		t.Fatalf("logo %v %v", b, err)
	}
	if _, err := c.PutLogo(t.Context(), "stale", LogoIcon, strings.NewReader("png")); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale %v", err)
	}
	if _, err := c.PutLogo(t.Context(), "odd", LogoIcon, strings.NewReader("png")); !errors.Is(err, ErrNoResponse) {
		t.Fatalf("no reply %v", err)
	}
	if _, err := c.PutLogo(t.Context(), "v1", "banner", strings.NewReader("png")); !errors.Is(err, ErrInput) {
		t.Fatalf("slot %v", err)
	}
	if _, err := c.PutLogo(t.Context(), "v1", LogoFull, bytes.NewReader(make([]byte, maxLogo+1))); !errors.Is(err, ErrInput) {
		t.Fatalf("size %v", err)
	}
	if _, err := c.PutLogo(t.Context(), "v1", LogoFavicon, failingReader{}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("read %v", err)
	}
}
