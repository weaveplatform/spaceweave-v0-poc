package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

type refs struct{}

func (refs) Ref(kind, id string) string { return kind + ":" + id }
func (refs) SRN(s kernel.SRN) string    { return "<" + string(s) + ">" }
func (refs) Actor(string) string        { return "Sam" }

// TestUnitIdentityEventSentences: each event type reads as a sentence
// in the audit log, whatever its data holds.
func TestUnitIdentityEventSentences(t *testing.T) {
	t.Parallel()
	cat, err := kernel.NewEventCatalogue(api.EventTypes())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		def  kernel.EventType
		data string
		want string
	}{
		{api.EventUserInvited.EventType, `{"user":"u2","groups":["g1","g2"]}`, "Sam invited user:u2 into group:g1, group:g2"},
		{api.EventUserInvited.EventType, `{"user":"u2"}`, "Sam invited user:u2"},
		{api.EventUserCreated.EventType, `{"user":"u1","via":"setup"}`, "user:u1 set up Spaceweave as its first administrator"},
		{api.EventUserCreated.EventType, `{"user":"u1","via":"sso","provider":"p"}`, "first signed in through identity-provider:p"},
		{api.EventUserUpdated.EventType, `{"user":"u2","name":"B","status":"disabled","groups":[]}`, "renamed them, made them disabled, put them in no groups"},
		{api.EventUserUpdated.EventType, `{"user":"u2"}`, "changed nothing"},
		{api.EventCodeIssued.EventType, `{"user":"u2","purpose":"invite"}`, "made a new invitation for user:u2"},
		{api.EventCodeIssued.EventType, `{"user":"u2","purpose":"reset"}`, "password reset link"},
		{api.EventUserRecovered.EventType, `{"user":"u2"}`, "from the server's console"},
		{api.EventPasswordSet.EventType, `{"user":"u2","purpose":"invite"}`, "accepted their invitation"},
		{api.EventPasswordSet.EventType, `{"user":"u2","purpose":"reset"}`, "reset their password"},
		{api.EventSignedIn.EventType, `{"user":"u2","method":"password"}`, "signed in with a password"},
		{
			api.EventSignedIn.EventType, `{"user":"u2","method":"sso","provider":"p","groups":["g"],"groupsKept":"x"}`,
			"through identity-provider:p; their groups are now group:g; their groups were left as they were: x",
		},
		{api.EventSSOLinked.EventType, `{"user":"u2","provider":"p"}`, "linked to their sign-in through identity-provider:p"},
		{api.EventSignInRefused.EventType, `{"provider":"p","reason":"expired","detail":"late"}`, "was refused (expired): late"},
		{api.EventGroupCreated.EventType, `{"group":"g"}`, "created the group group:g"},
		{api.EventGroupUpdated.EventType, `{"group":"g","name":"N","previous":{"name":"O"}}`, "renamed the group O to group:g"},
		{api.EventGroupUpdated.EventType, `{"group":"g","previous":{}}`, "changed the description of group:g"},
		{api.EventGroupDeleted.EventType, `{"group":"g","name":"Old"}`, "deleted the group Old"},
		{api.EventMemberAdded.EventType, `{"group":"g","user":"u"}`, "added user:u to group:g"},
		{api.EventMemberRemoved.EventType, `{"group":"g","user":"u"}`, "removed user:u from group:g"},
		{api.EventPolicyCreated.EventType, `{"policy":"P","kind":"identity"}`, "created the identity policy P"},
		{api.EventPolicyDeleted.EventType, `{"policy":"P"}`, "deleted the policy P"},
		{api.EventPolicyVersionCreated.EventType, `{"policy":"P","version":"v2","default":true}`, "saved version v2 of P and put it in force"},
		{api.EventPolicyVersionDeleted.EventType, `{"policy":"P","version":"v1"}`, "deleted version v1 of P"},
		{api.EventDefaultVersionSet.EventType, `{"policy":"P","version":"v1"}`, "put version v1 of P in force"},
		{api.EventPolicyAttached.EventType, `{"principal":"group/g","policy":"P"}`, "attached P to group:g"},
		{api.EventPolicyDetached.EventType, `{"principal":"user/u","policy":"P"}`, "detached P from user:u"},
		{api.EventInlinePolicySaved.EventType, `{"principal":"user/u","name":"L3"}`, "saved the inline policy L3 of user:u"},
		{api.EventInlinePolicyDeleted.EventType, `{"principal":"user/u","name":"L3"}`, "deleted the inline policy L3 of user:u"},
		{api.EventBoundarySet.EventType, `{"principal":"token/t","policy":"R"}`, "limited token:t to R"},
		{api.EventBoundaryRemoved.EventType, `{"principal":"token/t"}`, "removed the permissions boundary of token:t"},
		{api.EventGuardrailAttached.EventType, `{"policy":"G","target":"srn:x"}`, "attached the guardrail G to <srn:x>"},
		{api.EventGuardrailDetached.EventType, `{"policy":"G","target":"srn:x"}`, "detached the guardrail G from <srn:x>"},
		{api.EventTokenCreated.EventType, `{"token":"t","kind":"application"}`, "issued the application token token:t"},
		{api.EventTokenRevoked.EventType, `{"token":"t","kind":"personal","name":"laptop"}`, "revoked the personal token laptop"},
		{api.EventTokenRevoked.EventType, `{"token":"t","kind":"personal"}`, "revoked the personal token token:t"},
		{api.EventProviderCreated.EventType, `{"provider":"p"}`, "added the single sign-on provider identity-provider:p"},
		{api.EventProviderUpdated.EventType, `{"provider":"p","enabled":true}`, "turned on single sign-on"},
		{api.EventProviderUpdated.EventType, `{"provider":"p","enabled":false}`, "turned off single sign-on"},
		{api.EventProviderUpdated.EventType, `{"provider":"p"}`, "changed the single sign-on provider"},
		{api.EventProviderDeleted.EventType, `{"provider":"p","name":"Entra"}`, "removed the single sign-on provider Entra"},
		{api.EventProviderDeleted.EventType, `{"provider":"p"}`, "removed the single sign-on provider p"},
		{
			api.EventSettingsUpdated.EventType, `{"anonymousViewing":true,"localSignIn":false,"sessionIdle":"1h","previous":{}}`,
			"turned on viewing without signing in, turned off password sign-in, changed how long sessions last",
		},
		{api.EventSettingsUpdated.EventType, `{"previous":{}}`, "saved the sign-in settings unchanged"},
		{
			api.EventAccessDenied.EventType, `{"action":"floorplans:ApproveFloorPlan","resource":"srn:p","reason":"no-allow"}`,
			"Sam was refused floorplans:ApproveFloorPlan on <srn:p>: no policy of theirs allows it",
		},
		{api.EventAccessDenied.EventType, `{"action":"a","resource":"r","reason":"explicit-deny","policy":"D"}`, ": D denies it"},
		{api.EventAccessDenied.EventType, `{"action":"a","resource":"r","reason":"guardrail","policy":"G"}`, "the guardrail G doesn't allow it"},
		{api.EventAccessDenied.EventType, `{"action":"a","resource":"r","reason":"boundary","policy":"B"}`, "boundary B doesn't allow it"},
	} {
		got := cat.Render(refs{}, kernel.Event{Type: c.def.Type, Data: json.RawMessage(c.data)})
		if !strings.Contains(got, c.want) {
			t.Errorf("%s %s: %q, want %q", c.def.Type, c.data, got, c.want)
		}
	}
	if api.EventAccessDenied.Outcome != kernel.OutcomeRefused || api.EventSignInRefused.Outcome != kernel.OutcomeRefused {
		t.Fatal("refusals")
	}
}

func TestUnitDeniedBecause(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		reasons []kernel.Reason
		want    [3]string
	}{
		{nil, [3]string{api.DeniedNoAllow, "", ""}},
		{
			[]kernel.Reason{{Effect: kernel.Allow, Kind: kernel.KindIdentity, Policy: "A"}, {Effect: kernel.Deny, Kind: kernel.KindIdentity, Policy: "D", Sid: "s"}},
			[3]string{api.DeniedExplicit, "D", "s"},
		},
		{[]kernel.Reason{{Effect: kernel.Deny, Kind: kernel.KindGuardrail, Policy: "G", Sid: "g", Ceiling: true}}, [3]string{api.DeniedGuardrail, "G", "g"}},
		{[]kernel.Reason{{Effect: kernel.Deny, Kind: kernel.KindBoundary, Policy: "B", Ceiling: true}}, [3]string{api.DeniedBoundary, "B", ""}},
		{[]kernel.Reason{{Effect: kernel.Deny, Kind: kernel.KindIdentity, Ceiling: true}}, [3]string{api.DeniedNoAllow, "", ""}},
	} {
		r, p, s := api.DeniedBecause(kernel.Decision{Outcome: kernel.ImplicitDeny, Reasons: c.reasons})
		if [3]string{r, p, s} != c.want {
			t.Errorf("%+v: %s %s %s", c.reasons, r, p, s)
		}
	}
}
