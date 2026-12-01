package password

import (
	"errors"
	"strings"
	"testing"
	"testing/iotest"
)

func TestUnitHashAndVerify(t *testing.T) {
	h := New(Cheap)
	hash, err := h.Hash("correct horse battery staple")
	if err != nil || !strings.HasPrefix(hash, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Fatalf("hash %q (%v)", hash, err)
	}
	other, _ := h.Hash("correct horse battery staple")
	if other == hash {
		t.Fatal("two hashes of one password share a salt")
	}
	for pw, want := range map[string]bool{"correct horse battery staple": true, "Correct horse battery staple": false, "": false} {
		if ok, err := h.Verify(hash, pw); err != nil || ok != want {
			t.Errorf("Verify(%q) = %v %v", pw, ok, err)
		}
	}
	// A hash made at another cost still verifies: the cost is in the hash.
	stronger, _ := New(Cost{MemoryKiB: 128, Passes: 2, Threads: 2}).Hash("pw")
	if ok, err := h.Verify(stronger, "pw"); !ok || err != nil {
		t.Fatalf("other cost: %v %v", ok, err)
	}
}

func TestUnitNoHashNeverMatches(t *testing.T) {
	if ok, err := New(Cheap).Verify("", "anything"); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
}

func TestUnitMalformedHashes(t *testing.T) {
	h := New(Cheap)
	for _, bad := range []string{
		"plain", "$bcrypt$x$y$z$w", "$argon2id$v=18$m=64,t=1,p=1$c2FsdA$a2V5",
		"$argon2id$v=19$m=0,t=1,p=1$c2FsdA$a2V5", "$argon2id$v=19$m=64,t=99,p=1$c2FsdA$a2V5",
		"$argon2id$v=19$m=64,t=1,p=1$!!$a2V5", "$argon2id$v=19$m=64,t=1,p=1$c2FsdA$!!",
		"$argon2id$v=19$m=64,t=1,p=1$c2FsdA$", "$argon2id$vx$m=64,t=1,p=1$c2FsdA$a2V5",
		"$argon2id$v=19$mx$c2FsdA$a2V5",
	} {
		if _, err := h.Verify(bad, "pw"); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestUnitNoRandomness(t *testing.T) {
	h := &Hasher{Cost: Cheap, Random: iotest.ErrReader(errors.New("no entropy"))}
	if _, err := h.Hash("pw"); err == nil {
		t.Fatal("hashed without a salt")
	}
	if _, err := h.Verify("", "pw"); err == nil {
		t.Fatal("dummy verify without a salt")
	}
}
