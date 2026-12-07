package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

// TestUnitPoliciesOnAClosedDatabase: every policy read and write reports a
// failed database rather than answering as if nothing were held, which
// would deny (or, for a guardrail, allow) on a guess.
func TestUnitPoliciesOnAClosedDatabase(t *testing.T) {
	db, err := sqldb.Open(t.Context(), "sqlite:"+sqldb.Memory)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(t.Context(), store.Migrations()); err != nil {
		t.Fatal(err)
	}
	s := store.New(db)
	_ = db.Close()
	ctx := t.Context()
	now := time.Now()
	who := api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_x"}
	p := store.PolicyRecord{ID: "P", Kind: kernel.KindIdentity}
	for name, call := range map[string]func(context.Context) error{
		"Policies":     func(ctx context.Context) error { _, err := s.Policies(ctx); return err },
		"Policy":       func(ctx context.Context) error { _, err := s.Policy(ctx, "P"); return err },
		"CreatePolicy": func(ctx context.Context) error { return s.CreatePolicy(ctx, p, "{}") },
		"AddVersion": func(ctx context.Context) error {
			return s.AddVersion(ctx, p, store.VersionRecord{PolicyID: "P", Version: 2}, true)
		},
		"Versions":         func(ctx context.Context) error { _, err := s.Versions(ctx, "P"); return err },
		"DefaultDocuments": func(ctx context.Context) error { _, err := s.DefaultDocuments(ctx); return err },
		"DeleteVersion":    func(ctx context.Context) error { return s.DeleteVersion(ctx, "P", 2, now) },
		"SetDefault":       func(ctx context.Context) error { return s.SetDefault(ctx, "P", 2, now) },
		"DeletePolicy":     func(ctx context.Context) error { return s.DeletePolicy(ctx, "P") },
		"Attachments":      func(ctx context.Context) error { _, err := s.Attachments(ctx, who); return err },
		"AllAttachments":   func(ctx context.Context) error { _, err := s.Attachments(ctx); return err },
		"Boundaries":       func(ctx context.Context) error { _, err := s.Boundaries(ctx, who); return err },
		"Attach": func(ctx context.Context) error {
			return s.Attach(ctx, store.Attachment{Principal: who, PolicyID: "P"}, now)
		},
		"Detach": func(ctx context.Context) error { return s.Detach(ctx, store.Attachment{Principal: who, PolicyID: "P"}) },
		"SetBoundary": func(ctx context.Context) error {
			return s.SetBoundary(ctx, store.Attachment{Principal: who, PolicyID: "P"}, now)
		},
		"DeleteBoundary": func(ctx context.Context) error { return s.DeleteBoundary(ctx, who) },
		"Inline":         func(ctx context.Context) error { _, err := s.Inline(ctx, who); return err },
		"PutInline": func(ctx context.Context) error {
			return s.PutInline(ctx, store.InlineRecord{Principal: who, Name: "N"})
		},
		"DeleteInline":    func(ctx context.Context) error { return s.DeleteInline(ctx, who, "N") },
		"ForgetPrincipal": func(ctx context.Context) error { return s.ForgetPrincipal(ctx, who) },
		"Guardrails":      func(ctx context.Context) error { _, err := s.Guardrails(ctx); return err },
		"AttachGuardrail": func(ctx context.Context) error {
			return s.AttachGuardrail(ctx, store.GuardrailRecord{PolicyID: "P", Target: kernel.OrganisationSRN})
		},
		"DetachGuardrail": func(ctx context.Context) error { return s.DetachGuardrail(ctx, "P", kernel.OrganisationSRN) },
		"TouchAccess":     func(ctx context.Context) error { return s.TouchAccess(ctx, who, kernel.GetFloorPlan, now) },
		"LastAccessed":    func(ctx context.Context) error { _, err := s.LastAccessed(ctx, who); return err },
		"Members":         func(ctx context.Context) error { _, err := s.Members(ctx, "editor"); return err },
		"MemberCounts":    func(ctx context.Context) error { _, err := s.MemberCounts(ctx); return err },
		"AddMember":       func(ctx context.Context) error { return s.AddMember(ctx, "editor", "usr_x", now) },
		"RemoveMember":    func(ctx context.Context) error { return s.RemoveMember(ctx, "editor", "usr_x") },
		"SetRoles":        func(ctx context.Context) error { return s.SetRoles(ctx, "usr_x", []string{"editor"}, now) },
	} {
		if err := call(ctx); err == nil {
			t.Errorf("%s on a closed database", name)
		}
	}
}
