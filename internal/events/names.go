package events

import (
	"context"
	"maps"
	"strings"
	"sync"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// names resolves an audit log page's references with what each module's
// directory says now, read once per page and only if a sentence needs one.
type names struct {
	m    *Module
	ctx  context.Context //nolint:containedctx // one page's reads, done lazily within its request
	once sync.Once
	all  map[string]string
}

func (m *Module) names(ctx context.Context) *names { return &names{m: m, ctx: ctx} }

func (n *names) load() map[string]string {
	n.once.Do(func() {
		n.all = map[string]string{}
		for _, d := range n.m.dirs {
			found, err := d(n.ctx)
			if err != nil {
				n.m.log.Warn("names for the audit log", "err", err)
				continue
			}
			maps.Copy(n.all, found)
		}
		if subs, err := n.m.st.Subscriptions(n.ctx, false); err == nil {
			for _, s := range subs {
				name := s.Description
				if name == "" {
					name = s.URL
				}
				n.all["event-subscription/"+s.ID] = name
			}
		}
	})
	return n.all
}

// Ref is kind/id's name, or the id when nothing names it now.
func (n *names) Ref(kind, id string) string {
	if name, ok := n.load()[kind+"/"+id]; ok && name != "" {
		return name
	}
	return id
}

// fixed are resources that have no id.
var fixed = map[kernel.SRN]string{
	kernel.OrganisationSRN: "the organisation",
	kernel.SettingsSRN:     "the sign-in settings",
	kernel.BrandSRN:        "the brand",
	kernel.RuntimeSRN:      "the runtime diagnostics",
	kernel.EventLogSRN:     "the audit log",
}

// SRN names a resource by its last kind/id pair: a plan by its title,
// wherever it is; a pattern by what it covers.
func (n *names) SRN(s kernel.SRN) string {
	if name, ok := fixed[s]; ok {
		if s == kernel.OrganisationSRN {
			if org, ok := n.load()["organisation/default"]; ok {
				return org
			}
		}
		return name
	}
	_, _, res, ok := s.Parts()
	if !ok {
		if s == "*" {
			return "everything"
		}
		return string(s)
	}
	parts := strings.Split(res, "/")
	if len(parts) < 2 {
		return res
	}
	kind, id := parts[len(parts)-2], parts[len(parts)-1]
	if id == "*" {
		return "every " + kind
	}
	return n.Ref(kind, id)
}

// Actor names an event's actor.
func (n *names) Actor(ref string) string {
	switch ref {
	case kernel.ActorSystem:
		return "Spaceweave"
	case string(kernel.KindAnonymous):
		return "Someone not signed in"
	}
	kind, id, ok := strings.Cut(ref, "/")
	if !ok {
		return ref
	}
	if kind == "sso" {
		return "Single sign-on through " + n.Ref("identity-provider", id)
	}
	return n.Ref(kind, id)
}
