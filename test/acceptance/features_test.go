package acceptance

import (
	"bufio"
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/weaveplatform/spaceweave/internal/floorplans/processing/dxf/dxftest"
)

//go:embed features/*/*.feature
var acceptanceFeatures embed.FS

// readingLine is one line of `operator resources`, whichever of its memory
// forms the host gives.
var readingLine = regexp.MustCompile(
	`^\d\d:\d\d:\d\d  memory \d[\d,]* MB .* CPU ([0-9.]+%|–) of \d+ cores  tasks \d+  clean-ups \d+ \(last [0-9.]+ ms\)$`)

type featureWorld struct {
	t         *testing.T
	server    *serving
	status    int
	header    http.Header
	body      []byte
	id        string
	source    string
	duplicate bool
	cliCode   int
	cliError  string
	// cliOutput is what the last CLI run that keeps its output printed.
	cliOutput string
	// lastVersion is the brand version the last save was based on.
	lastVersion string
	// places are the ids of the sites, buildings and floors made, by name.
	places map[string]string
	// tokens are personal tokens and sessions are session cookies, by the
	// role of the person they belong to; the first administrator's token is
	// "administrator".
	tokens, sessions map[string]string
	// revoked is a token that has been revoked.
	revoked string
	// stopped is the output of a server that refused to start.
	refused string
	// streams are the readings streams the scenario holds open, oldest
	// first.
	streams []*heldStream
}

// heldStream is an open readings stream.
type heldStream struct {
	body   *bufio.Reader
	close  func()
	cancel context.CancelFunc
}

func TestAccFeatures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stopping the server needs an interrupt signal")
	}
	// The existing real-process harness owns temporary sites and coverage.
	// Each scenario stops its server before the next scenario starts.
	var world *featureWorld
	suite := godog.TestSuite{
		Name: "spaceweave",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
				world = &featureWorld{t: t}
				return ctx, nil
			})
			sc.After(
				func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
					// An open stream would hold the server's shutdown up
					// until the stream ends, so close them first.
					for _, s := range world.streams {
						s.close()
					}
					if world.server != nil {
						world.server.stop()
					}
					return ctx, nil
				},
			)
			sc.Step(`^a running SpaceWeave server$`, func() { world.start() })
			identitySteps(sc, func() *featureWorld { return world })
			sc.Step(
				`^an? "([^"]+)" client sends "([^"]+)" to "([^"]+)"$`,
				func(credential, method, path string) error {
					return world.request(credential, method, path, "", false)
				},
			)
			sc.Step(
				`^an anonymous client sends "([^"]+)" to "([^"]+)"$`,
				func(method, path string) error {
					return world.request("anonymous", method, path, "", false)
				},
			)
			sc.Step(
				`^a client sends guarded JSON '([^']*)' to "([^"]+)"$`,
				func(body, path string) error {
					return world.request("administrator", http.MethodPost, path, body, true)
				},
			)
			sc.Step(
				`^the response is a (\d+) problem "([^"]+)"$`,
				func(status int, slug string) error { return world.problem(status, slug) },
			)
			sc.Step(
				`^the response has HTTP status (\d+)$`,
				func(status int) error { return world.hasStatus(status) },
			)
			sc.Step(`^the response challenges for a bearer credential$`, func() error {
				if !strings.HasPrefix(world.header.Get("WWW-Authenticate"), "Bearer ") {
					return fmt.Errorf("missing bearer challenge: %v", world.header)
				}
				return nil
			})
			sc.Step(
				`^runtime diagnostics identify the tracer and worker concurrency$`,
				func() error { return world.runtime() },
			)
			sc.Step(
				`^runtime diagnostics report the blob store without a local path$`,
				func() error { return world.storage(true) },
			)
			sc.Step(
				`^the product info reports the blob store backend only$`,
				func() error { return world.storage(false) },
			)
			sc.Step(
				`^the remote CLI uploads an office drawing$`,
				func() error { return world.upload(false) },
			)
			sc.Step(
				`^the remote CLI uploads the same drawing again$`,
				func() error { return world.upload(true) },
			)
			sc.Step(`^the upload identifies the existing floorplan as a duplicate$`, func() error {
				if !world.duplicate {
					return fmt.Errorf("upload did not identify a duplicate")
				}
				return nil
			})
			sc.Step(
				`^the drawing reaches draft processing state$`,
				func() error { return world.waitForDraft() },
			)
			sc.Step(
				`^the remote CLI lists the imported floorplan$`,
				func() error { return world.catalogue(1) },
			)
			sc.Step(
				`^the product catalogue contains exactly (\d+) floorplan$`,
				func(count int) error { return world.catalogue(count) },
			)
			sc.Step(
				`^the remote CLI downloads its model through the product API$`,
				func() error { return world.model() },
			)
			sc.Step(
				`^the remote CLI approves the floorplan$`,
				func() error { _, err := world.cli("floorplans", "approve", world.id); return err },
			)
			sc.Step(
				`^the remote CLI reads an approved floorplan$`,
				func() error { return world.approved() },
			)
			sc.Step(
				`^the operator runtime reports (\d+) approved floorplan$`,
				func(count int) error { return world.approvedCount(count) },
			)
			sc.Step(`^server logs contain no credentials$`, func() error {
				log := world.server.log.String()
				for _, secret := range append(mapValues(world.tokens), adminPassword, setupCode) {
					if strings.Contains(log, secret) {
						return fmt.Errorf("credential leaked in server logs")
					}
				}
				return nil
			})
			sc.Step(`^the remote CLI uses a viewer's token for operator runtime$`, func() {
				_, world.cliError, world.cliCode = control(t, world.server.base, world.token("viewer"), "operator", "runtime")
			})
			sc.Step(`^the remote CLI uses a viewer's token for operator resources$`, func() {
				_, world.cliError, world.cliCode = control(t, world.server.base, world.token("viewer"),
					"operator", "resources", "--count", "1")
			})
			sc.Step(`^the remote CLI prints (\d+) runtime readings$`, func(count string) {
				var out []byte
				out, world.cliError, world.cliCode = control(t, world.server.base, world.token("administrator"),
					"operator", "resources", "--count", count)
				world.cliOutput = string(out)
				t.Logf("operator resources printed:\n%s", out)
			})
			sc.Step(`^the CLI printed (\d+) reading lines$`, func(count int) error {
				lines := strings.Split(strings.TrimSuffix(world.cliOutput, "\n"), "\n")
				if world.cliCode != 0 || len(lines) != count {
					return fmt.Errorf("CLI exit %d, %d lines: %s%s", world.cliCode, len(lines), world.cliOutput, world.cliError)
				}
				for _, line := range lines {
					if !readingLine.MatchString(line) {
						return fmt.Errorf("not a reading line: %q", line)
					}
				}
				return nil
			})
			sc.Step(`^the CLI exits with a runtime failure and a (\d+) problem$`, func(status string) error {
				if world.cliCode != 1 || !strings.Contains(world.cliError, status) {
					return fmt.Errorf("CLI exit %d: %s", world.cliCode, world.cliError)
				}
				return nil
			})
			sc.Step(`^the remote CLI saves the layout with a tree added$`, func() error {
				return world.editLayout("save", true, "")
			})
			sc.Step(`^the remote CLI saves the layout with a tree outside the floor$`, func() error {
				return world.editLayout("save", false, "")
			})
			sc.Step(`^the remote CLI publishes the layout from an earlier version of the floorplan$`, func() error {
				return world.editLayout("publish", true, "2000-01-01T00:00:00Z")
			})
			sc.Step(`^the remote CLI deletes the floorplan$`, func() error {
				_, err := world.cli("floorplans", "delete", world.id)
				return err
			})
			sc.Step(`^the floorplan can no longer be read$`, func() error {
				_, stderr, code := control(t, world.server.base, world.token("administrator"), "floorplans", "get", world.id)
				if code != 1 || !strings.Contains(stderr, "404") {
					return fmt.Errorf("get after delete: exit %d %s", code, stderr)
				}
				return nil
			})
			sc.Step(`^the floorplan is still a draft with a saved edit$`, func() error { return world.savedEdit() })
			sc.Step(`^the remote CLI publishes the saved edit$`, func() error { return world.publishSaved() })
			sc.Step(`^the model has the tree and the traced model does not$`, func() error { return world.publishedTree() })
			sc.Step(
				`^an? "([^"]+)" client opens the runtime resources stream$`,
				func(ctx context.Context, role string) error { return world.openStream(ctx, role, false) },
			)
			sc.Step(
				`^an? "([^"]+)" client holds two runtime resources streams open$`,
				func(ctx context.Context, role string) error {
					for range 2 {
						if err := world.openStream(ctx, role, true); err != nil {
							return err
						}
					}
					return nil
				},
			)
			sc.Step(`^the stream sends a reading with memory for data$`, func() error { return world.streamedReading() })
			brandingSteps(sc, func() *featureWorld { return world })
			workplaceSteps(sc, func() *featureWorld { return world })
		},
		Options: &godog.Options{
			Format: "pretty", Paths: []string{"features"}, Strict: true,
			TestingT: t, Concurrency: 1, FS: acceptanceFeatures,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("acceptance features failed")
	}
}

func (w *featureWorld) start() { w.started(serve(w.t, newAutoSite(w.t))) }

// started notes a server, and its first administrator's token when someone
// has set it up.
func (w *featureWorld) started(v *serving) {
	w.server = v
	w.tokens, w.sessions = map[string]string{}, map[string]string{}
	if v.token != "" {
		w.tokens["administrator"] = v.token
	}
}

// session is a session cookie of a person with role, invited by the
// administrator the first time it is asked for.
func (w *featureWorld) session(role string) string {
	if c, ok := w.sessions[role]; ok {
		return c
	}
	w.sessions[role] = invite(w.t, w.server.base, w.tokens["administrator"], role+"@example.test", role)
	return w.sessions[role]
}

// token is a personal token of a person with role. A viewer may not have
// personal tokens, so a viewer's is an application token that may only
// view, which is what a viewer may do.
func (w *featureWorld) token(role string) string {
	if t, ok := w.tokens[role]; ok {
		return t
	}
	if role == "viewer" {
		w.tokens[role] = applicationToken(w.t, w.server.base, w.tokens["administrator"], "ViewOnlyAccess")
	} else {
		w.tokens[role] = personalToken(w.t, w.server.base, w.session(role), role)
	}
	return w.tokens[role]
}

func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func (w *featureWorld) request(credential, method, path, body string, guarded bool) error {
	req, err := http.NewRequestWithContext(
		w.t.Context(),
		method,
		w.server.base+path,
		strings.NewReader(body),
	)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	switch role, viaSession := strings.CutSuffix(credential, " session"); {
	case credential == "anonymous":
	case credential == "revoked":
		req.Header.Set("Authorization", "Bearer "+w.revoked)
	case viaSession:
		req.Header.Set("Cookie", w.session(role))
	default:
		req.Header.Set("Authorization", "Bearer "+w.token(credential))
	}
	if guarded {
		req.Header.Set("X-Spaceweave", "1")
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request: %w", err)
	}
	defer res.Body.Close() //nolint:errcheck // read-only response
	w.status, w.header = res.StatusCode, res.Header.Clone()
	w.body, err = io.ReadAll(res.Body)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	return nil
}

// streamEventWait bounds the wait for a stream's next event; readings come
// every second.
const streamEventWait = 5 * time.Second

// openResourceStream opens the readings stream with token. Cancelling ctx,
// or the returned cancel, closes it.
func openResourceStream(ctx context.Context, base, token string) (*heldStream, *http.Response, error) {
	ctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/operator/v1/runtime/resources", nil)
	if err != nil {
		cancel()
		return nil, nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	timer := time.AfterFunc(streamEventWait, cancel)
	defer timer.Stop()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		return nil, nil, fmt.Errorf("open stream: %w", err)
	}
	return &heldStream{
		body:   bufio.NewReader(res.Body),
		cancel: cancel,
		close: func() {
			cancel()
			_ = res.Body.Close()
		},
	}, res, nil
}

// event reads the next event, without the blank line that ends it. It is
// io.EOF when the server has ended the stream between events.
func (s *heldStream) event() (string, error) {
	timer := time.AfterFunc(streamEventWait, s.cancel)
	defer timer.Stop()
	var lines []string
	for {
		line, err := s.body.ReadString('\n')
		if errors.Is(err, io.EOF) && len(lines) == 0 && line == "" {
			return "", io.EOF
		}
		if err != nil {
			return "", fmt.Errorf("read event after %q: %w", lines, err)
		}
		if line = strings.TrimSuffix(line, "\n"); line == "" {
			return strings.Join(lines, "\n"), nil
		}
		lines = append(lines, line)
	}
}

// openStream opens the readings stream as role. A 200 is held open in
// w.streams once its retry has arrived; any other answer is recorded as
// request records it, for the problem steps, unless held requires a 200.
func (w *featureWorld) openStream(ctx context.Context, role string, held bool) error {
	s, res, err := openResourceStream(ctx, w.server.base, w.token(role))
	if err != nil {
		return err
	}
	w.status, w.header = res.StatusCode, res.Header.Clone()
	if res.StatusCode != http.StatusOK {
		defer s.close()
		if w.body, err = io.ReadAll(res.Body); err != nil {
			return fmt.Errorf("read response: %w", err)
		}
		if held {
			return fmt.Errorf("HTTP %d: %s", res.StatusCode, w.body)
		}
		return nil
	}
	w.streams = append(w.streams, s)
	ev, err := s.event()
	if err != nil {
		return err
	}
	if ev != "retry: 3000" {
		return fmt.Errorf("first event %q", ev)
	}
	return nil
}

// streamedReading checks the next event of the newest stream is a reading
// of a server that holds live data.
func (w *featureWorld) streamedReading() error {
	if len(w.streams) == 0 {
		return errors.New("no stream is open")
	}
	ev, err := w.streams[len(w.streams)-1].event()
	if err != nil {
		return err
	}
	_, data, ok := strings.Cut(ev, "\ndata: ")
	if !strings.HasPrefix(ev, "event: reading\nid: ") || !ok {
		return fmt.Errorf("not a reading: %q", ev)
	}
	var r struct{ Memory struct{ ForData int64 } }
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		return fmt.Errorf("decode reading: %w", err)
	}
	if r.Memory.ForData <= 0 {
		return fmt.Errorf("no memory for data: %s", data)
	}
	return nil
}

func (w *featureWorld) hasStatus(want int) error {
	if w.status != want {
		return fmt.Errorf("HTTP %d, want %d: %s", w.status, want, w.body)
	}
	return nil
}

func (w *featureWorld) problem(status int, slug string) error {
	if err := w.hasStatus(status); err != nil {
		return err
	}
	var p struct {
		Type, Title string
		Status      int
	}
	if err := json.Unmarshal(w.body, &p); err != nil {
		return fmt.Errorf("decode problem: %w", err)
	}
	if w.header.Get("Content-Type") != "application/problem+json" ||
		p.Type != "urn:spaceweave:problem:"+slug ||
		p.Status != status ||
		p.Title == "" {
		return fmt.Errorf("invalid problem response: %v %s", w.header, w.body)
	}
	return nil
}

func (w *featureWorld) runtime() error {
	var r struct {
		Tracer  string
		Workers int
		Queue   map[string]int
	}
	if err := json.Unmarshal(w.body, &r); err != nil {
		return fmt.Errorf("decode runtime: %w", err)
	}
	if r.Tracer != "auto" || r.Workers < 1 || len(r.Queue) != 6 {
		return fmt.Errorf("invalid runtime: %s", w.body)
	}
	return nil
}

// storage checks the blob store a surface reports. The server under test
// stores on disk, so neither surface may name a location: the operator
// surface shows only bucket URLs, and the product surface never shows one.
func (w *featureWorld) storage(operator bool) error {
	var r struct {
		Storage map[string]any
	}
	if err := json.Unmarshal(w.body, &r); err != nil {
		return fmt.Errorf("decode storage: %w", err)
	}
	if r.Storage["backend"] != "fs" || r.Storage["signedUrls"] != false {
		return fmt.Errorf("storage: %s", w.body)
	}
	if _, ok := r.Storage["location"]; ok {
		return fmt.Errorf("storage exposes a location (operator surface %v): %s", operator, w.body)
	}
	return nil
}

func (w *featureWorld) cli(args ...string) ([]byte, error) {
	out, stderr, code := control(w.t, w.server.base, w.token("administrator"), args...)
	if code != 0 {
		return nil, fmt.Errorf("CLI %v exit %d: %s %s", args, code, out, stderr)
	}
	return out, nil
}

func (w *featureWorld) upload(again bool) error {
	if !again {
		w.source = filepath.Join(w.t.TempDir(), "office.dxf")
		if err := os.WriteFile(w.source, dxftest.Office(4).Bytes(), 0o600); err != nil {
			return fmt.Errorf("write drawing: %w", err)
		}
	}
	out, err := w.cli("floorplans", "upload", w.source)
	if err != nil {
		return err
	}
	var result struct {
		Plan      struct{ ID string }
		Duplicate bool
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return fmt.Errorf("decode upload: %w", err)
	}
	if result.Plan.ID == "" || (again && result.Plan.ID != w.id) {
		return fmt.Errorf("unexpected uploaded plan: %s", out)
	}
	w.id, w.duplicate = result.Plan.ID, result.Duplicate
	return nil
}

func (w *featureWorld) waitForDraft() error {
	for deadline := time.Now().Add(time.Minute); ; {
		out, err := w.cli("floorplans", "processing", w.id)
		if err != nil {
			return err
		}
		var result struct{ Status string }
		if err := json.Unmarshal(out, &result); err != nil {
			return fmt.Errorf("decode processing: %w", err)
		}
		if result.Status == "draft" {
			return nil
		}
		if result.Status == "failed" || time.Now().After(deadline) {
			return fmt.Errorf("processing did not reach draft: %s\n%s", out, w.server.log)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func (w *featureWorld) catalogue(count int) error {
	out, err := w.cli("floorplans", "list", "--all")
	if err != nil {
		return err
	}
	var plans []struct{ ID string }
	if err := json.Unmarshal(out, &plans); err != nil {
		return fmt.Errorf("decode catalogue: %w", err)
	}
	if len(plans) != count || (count == 1 && plans[0].ID != w.id) {
		return fmt.Errorf("unexpected catalogue: %s", out)
	}
	return nil
}

func (w *featureWorld) model() error {
	path := filepath.Join(w.t.TempDir(), "model.json")
	if _, err := w.cli("floorplans", "artifact", w.id, "model", "--output", path); err != nil {
		return err
	}
	model, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read downloaded model: %w", err)
	}
	if !json.Valid(model) || bytes.Contains(model, []byte("generated/")) ||
		!bytes.Contains(model, []byte("/api/v1/floorplans/")) {
		return fmt.Errorf("invalid model or source URL: %s", model)
	}
	return nil
}

func (w *featureWorld) approved() error {
	out, err := w.cli("floorplans", "get", w.id)
	if err != nil {
		return err
	}
	var plan struct{ ID, Status string }
	if err := json.Unmarshal(out, &plan); err != nil {
		return fmt.Errorf("decode floorplan: %w", err)
	}
	if plan.ID != w.id || plan.Status != "approved" {
		return fmt.Errorf("unexpected floorplan: %s", out)
	}
	return nil
}

func (w *featureWorld) approvedCount(count int) error {
	out, err := w.cli("operator", "runtime")
	if err != nil {
		return err
	}
	var result struct{ Queue struct{ Approved int } }
	if err := json.Unmarshal(out, &result); err != nil {
		return fmt.Errorf("decode runtime: %w", err)
	}
	if result.Queue.Approved != count {
		return fmt.Errorf("unexpected runtime count: %s", out)
	}
	return nil
}
