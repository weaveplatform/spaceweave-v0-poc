package cli

import (
	"log/slog"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"

	application "github.com/weaveplatform/spaceweave/internal/app"
	"github.com/weaveplatform/spaceweave/internal/app/config"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
)

func TestUnitIdentityRecover(t *testing.T) {
	e := newEnv(t, tracer)
	c := config.Default()
	c.Output = e.vars["SPACEWEAVE_OUTPUT"]
	dbs, err := application.OpenDatabases(t.Context(), c, application.Schemas, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	people, err := application.OpenIdentity(dbs, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := people.SetupCode(t.Context(), "recover-test-code-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := people.Setup(t.Context(), idapi.SetupInput{
		Code: "recover-test-code-1", Name: "Ada", Email: "ada@example.test", Password: "correct horse battery",
	}); err != nil {
		t.Fatal(err)
	}
	_ = dbs.Close()

	if code := e.run("identity", "recover", "ada@example.test"); code != 0 {
		t.Fatalf("recover: %d %s", code, e.stderr)
	}
	if !regexp.MustCompile(`^[A-Z0-9]{5}(-[A-Z0-9]{5}){3}\nvalid until `).MatchString(e.stdout.String()) {
		t.Fatalf("output %q", e.stdout)
	}
	if code := e.run("identity", "recover", "nobody@example.test"); code != 1 || !strings.Contains(e.stderr.String(), "nobody@example.test") {
		t.Fatalf("unknown: %d %s", code, e.stderr)
	}
	if code := e.run("identity", "recover"); code != 2 {
		t.Fatal("no email")
	}
}

func TestUnitIdentityDemo(t *testing.T) {
	e := newEnv(t, tracer)
	out := e.vars["SPACEWEAVE_OUTPUT"]
	if code := e.run("identity", "demo", "--expires-in", "30m"); code != 0 {
		t.Fatalf("demo: %d %s", code, e.stderr)
	}
	// The passwords go to the file, never to the terminal.
	file := DemoAccountsFile(out)
	info, err := os.Stat(file)
	// Windows has no owner-only permission bits; os.Stat reports 0666 there.
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("accounts file %v %v", info, err)
	}
	b, _ := os.ReadFile(file)
	if strings.Count(string(b), "password:") != 4 || !strings.Contains(e.stdout.String(), file) || strings.Contains(e.stdout.String(), "password") {
		t.Fatalf("file %q\nstdout %q", b, e.stdout)
	}
	if code := e.run("identity", "demo"); code != 1 || !strings.Contains(e.stderr.String(), "nobody has set up") {
		t.Fatalf("again: %d %s", code, e.stderr)
	}
	if code := e.run("identity", "demo", "extra"); code != 2 {
		t.Fatal("an argument")
	}
}
