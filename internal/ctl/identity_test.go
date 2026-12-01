package ctl

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/weaveplatform/spaceweave/pkg/sdk"
)

// people is a server that knows one token, and records what it was sent.
func people(t *testing.T, seen *[]string) *httptest.Server {
	t.Helper()
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			body, _ := io.ReadAll(req.Body)
			*seen = append(*seen, req.Method+" "+req.URL.RequestURI()+" "+strings.TrimSpace(string(body)))
			if req.Header.Get("Authorization") != "Bearer swp_good" {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(401)
				_, _ = w.Write([]byte(`{"type":"urn:spaceweave:problem:unauthorized","title":"Unauthorized","status":401}`))
				return
			}
			next.ServeHTTP(w, req)
		})
	})
	reply := func(status int, v string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(v))
		}
	}
	me := `{"id":"u1","kind":"user","name":"Ada","roles":["administrator"],"capabilities":["plans.view"]}`
	token := `{"id":"t1","kind":"personal","name":"ci","hint":"swp_…abcd","createdBy":"user:u1","createdAt":"2026-01-01T00:00:00Z"}`
	user := `{"id":"u2","email":"bob@example.test","name":"Bob","status":"active","source":"local","roles":["viewer"],"createdAt":"2026-01-01T00:00:00Z","version":3}`
	r.Get(sdk.APIPrefix+"/me", reply(200, me))
	r.Get(sdk.APIPrefix+"/me/tokens", reply(200, `{"tokens":[`+token+`]}`))
	r.Post(sdk.APIPrefix+"/me/tokens", reply(201, `{"token":`+token+`,"secret":"swp_new"}`))
	r.Delete(sdk.APIPrefix+"/me/tokens/{id}", reply(204, ""))
	r.Get(sdk.OperatorPrefix+"/users", reply(200, `{"users":[`+user+`],"total":1}`))
	r.Post(sdk.OperatorPrefix+"/users", reply(201, `{"user":`+user+`,"invitation":{"code":"AAAAA-BBBBB-CCCCC-DDDDD","expiresAt":"2026-01-04T00:00:00Z"}}`))
	r.Get(sdk.OperatorPrefix+"/users/{id}", reply(200, user))
	r.Patch(sdk.OperatorPrefix+"/users/{id}", reply(200, user))
	r.Post(sdk.OperatorPrefix+"/users/{id}/password-reset", reply(200, `{"code":"AAAAA-BBBBB-CCCCC-DDDDD","expiresAt":"2026-01-04T00:00:00Z"}`))
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv
}

func runWith(t *testing.T, env map[string]string, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Execute(t.Context(), App{
		Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr,
		Getenv:     func(k string) (string, bool) { v, ok := env[k]; return v, ok },
		HTTPClient: &http.Client{},
	}, args)
	return code, stdout.String(), stderr.String()
}

func TestUnitLoginSavesTheTokenForThatServer(t *testing.T) {
	var seen []string
	srv := people(t, &seen)
	config := t.TempDir()
	env := map[string]string{"SPACEWEAVECTL_ENDPOINT": srv.URL, "XDG_CONFIG_HOME": config}
	file := filepath.Join(config, "spaceweave", "credentials")

	if code, _, stderr := runWith(t, env, "swp_bad\n", "login"); code != 1 || !strings.Contains(stderr, "401") {
		t.Fatalf("bad token: %d %s", code, stderr)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("a refused token was saved")
	}
	if code, _, stderr := runWith(t, env, "\n", "login"); code != 2 {
		t.Fatalf("no token: %d %s", code, stderr)
	}
	code, stdout, stderr := runWith(t, env, "swp_good\n", "login")
	if code != 0 || !strings.Contains(stdout, "as Ada") || strings.Contains(stdout+stderr, "swp_good") {
		t.Fatalf("login: %d %s %s", code, stdout, stderr)
	}
	st, err := os.Stat(file)
	// Windows has no Unix permission bits: Stat reports 0666 for any writable file.
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatal(st, err)
	}
	// The saved token is used without SPACEWEAVECTL_TOKEN.
	if code, stdout, _ := runWith(t, env, "", "whoami"); code != 0 || !strings.Contains(stdout, `"name": "Ada"`) {
		t.Fatalf("whoami: %d %s", code, stdout)
	}
	// SPACEWEAVECTL_TOKEN wins over it.
	env["SPACEWEAVECTL_TOKEN"] = "swp_other"
	if code, _, _ := runWith(t, env, "", "whoami"); code != 1 {
		t.Fatal("the environment's token wasn't used")
	}
	delete(env, "SPACEWEAVECTL_TOKEN")
	if code, stdout, _ := runWith(t, env, "", "logout"); code != 0 || !strings.Contains(stdout, "Forgot") {
		t.Fatal(stdout)
	}
	var saved map[string]string
	data, _ := os.ReadFile(file)
	if json.Unmarshal(data, &saved) != nil || len(saved) != 0 {
		t.Fatalf("after logout: %s", data)
	}
	// A broken file is reported, not ignored.
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runWith(t, env, "", "whoami"); code != 1 || !strings.Contains(stderr, "credentials") {
		t.Fatalf("broken file: %d %s", code, stderr)
	}
	// Without a home there is nowhere to save.
	if code, _, _ := runWith(t, map[string]string{"SPACEWEAVECTL_ENDPOINT": srv.URL}, "swp_good\n", "login"); code != 2 {
		t.Fatal("login without a home")
	}
	home := t.TempDir()
	if credentialsFile(func(k string) (string, bool) { return map[string]string{"HOME": home}[k], k == "HOME" }) !=
		filepath.Join(home, ".config", "spaceweave", "credentials") {
		t.Fatal("home credentials file")
	}
}

func TestUnitIdentityCommands(t *testing.T) {
	var seen []string
	srv := people(t, &seen)
	env := map[string]string{"SPACEWEAVECTL_ENDPOINT": srv.URL, "SPACEWEAVECTL_TOKEN": "swp_good"}
	for _, args := range [][]string{
		{"tokens", "list"},
		{"tokens", "create", "--name", "ci", "--expires-in-days", "30"},
		{"tokens", "revoke", "t1"},
		{"users", "list", "--query", "bob", "--status", "active"},
		{"users", "invite", "--email", "bob@example.test", "--name", "Bob", "--role", "editor"},
		{"users", "disable", "u2"},
		{"users", "enable", "u2"},
		{"users", "reset-password", "u2"},
	} {
		if code, _, stderr := runWith(t, env, "", args...); code != 0 {
			t.Fatalf("%v: %d %s", args, code, stderr)
		}
	}
	all := strings.Join(seen, "\n")
	for _, want := range []string{
		`POST /api/v1/me/tokens {"expiresInDays":30,"name":"ci"}`,
		"DELETE /api/v1/me/tokens/t1",
		"GET /operator/v1/users?count=",
		`POST /operator/v1/users {"email":"bob@example.test","name":"Bob","roles":["editor"]}`,
		`PATCH /operator/v1/users/u2?basedOn=3 {"status":"disabled"}`,
		`PATCH /operator/v1/users/u2?basedOn=3 {"status":"active"}`,
		"POST /operator/v1/users/u2/password-reset",
	} {
		if !strings.Contains(all, want) && !strings.Contains(all, strings.Replace(want, "count=", "q=bob", 1)) {
			t.Errorf("not sent: %s\n%s", want, all)
		}
	}
	if code, _, stderr := runWith(t, env, "", "users", "disable", "u2", "extra"); code != 2 {
		t.Fatalf("extra argument: %d %s", code, stderr)
	}
	env["SPACEWEAVECTL_TOKEN"] = "swp_bad"
	if code, _, _ := runWith(t, env, "", "users", "disable", "u2"); code != 1 {
		t.Fatal("refused lookup")
	}
	env["SPACEWEAVECTL_OPERATOR_TOKEN"] = "old"
	if code, _, stderr := runWith(t, env, "", "whoami"); code != 2 || !strings.Contains(stderr, "retired") {
		t.Fatalf("retired variable: %d %s", code, stderr)
	}
}
