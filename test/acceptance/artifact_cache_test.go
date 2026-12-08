package acceptance

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	server "github.com/weaveplatform/spaceweave/internal/floorplans/adapters/http"
	"github.com/weaveplatform/spaceweave/internal/floorplans/adapters/localimport/catalog"
)

// TestAccModelArtifactIsCompressedAndRevalidates proves the transport of the
// floor model through the real gateway: compressed, tagged, answered with 304
// when current, while another artifact keeps the portal's no-store.
func TestAccModelArtifactIsCompressedAndRevalidates(t *testing.T) {
	s := newSite(t, (&claude{}).script)
	run := startServe(t, s)
	token := claim(t, run.base)

	img := filepath.Join(s.dir, "Cache Studio.png")
	floorPlan(t, img, 4)
	data, err := os.ReadFile(img)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("image", "Cache Studio.png")
	_, _ = fw.Write(data)
	_ = mw.Close()
	up, _ := http.NewRequestWithContext(
		context.Background(), http.MethodPost, run.base+"/api/plans", &body,
	)
	up.Header.Set("Content-Type", mw.FormDataContentType())
	up.Header.Set(server.RequestHeader, "1")
	res, err := http.DefaultClient.Do(authorized(up, token))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("upload: %d", res.StatusCode)
	}
	id := s.waitFor("a draft", func(ps []catalog.Entry) bool {
		return len(ps) == 1 && ps[0].Status == catalog.Draft
	}, &run.log)[0].ID

	// Built by hand: a client that sets Accept-Encoding itself is not
	// decompressed for us, so the raw response is visible.
	get := func(kind string, header map[string]string) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequestWithContext(
			context.Background(), http.MethodGet,
			run.base+"/api/v1/floorplans/"+id+"/artifacts/"+kind, nil,
		)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(authorized(req, token))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close() //nolint:errcheck // test
		b, _ := io.ReadAll(res.Body)
		return res, b
	}

	res, packed := get("model", map[string]string{"Accept-Encoding": "gzip"})
	tag := res.Header.Get("ETag")
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Encoding") != "gzip" || tag == "" ||
		res.Header.Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("model: %d %v", res.StatusCode, res.Header)
	}
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil || !strings.Contains(string(plain), `"walls"`) {
		t.Fatalf("model body: %v %.200s", err, plain)
	}
	t.Logf("model bytes: %d compressed, %d plain", len(packed), len(plain))

	res, empty := get("model", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": tag})
	if res.StatusCode != http.StatusNotModified || len(empty) != 0 ||
		res.Header.Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("revalidate: %d %v %q", res.StatusCode, res.Header, empty)
	}

	res, _ = get("source", nil)
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" ||
		res.Header.Get("ETag") != "" {
		t.Fatalf("source: %d %v", res.StatusCode, res.Header)
	}
}
