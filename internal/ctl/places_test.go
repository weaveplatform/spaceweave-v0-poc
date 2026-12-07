package ctl

import (
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/pkg/sdk"
)

func TestUnitPlaces(t *testing.T) {
	f := newFixture(t)
	op := sdk.OperatorPrefix
	for _, c := range []struct {
		args []string
		// the requests sent, as "METHOD path?query body"; reads of the
		// places that come first are left out.
		want []string
	}{
		{[]string{"places", "get"}, []string{"GET " + sdk.APIPrefix + "/places"}},
		{[]string{"places", "list"}, []string{"GET " + op + "/places"}},
		{
			[]string{"organisation", "set", "--name", "Acme Ltd"},
			[]string{`PUT ` + op + `/organisation?basedOn=4 {"name":"Acme Ltd","region":"eu-west"}`},
		},
		{
			[]string{"organisation", "set", "--region", "", "--based-on", "2"},
			[]string{`PUT ` + op + `/organisation?basedOn=2 {"name":"Acme"}`},
		},
		{
			[]string{"sites", "create", "--name", "North", "--timezone", "UTC", "--latitude", "1.5", "--longitude", "2"},
			[]string{`POST ` + op + `/sites {"latitude":1.5,"longitude":2,"name":"North","timezone":"UTC"}`},
		},
		// Flags not given keep the site's values.
		{
			[]string{"sites", "update", "hq-1", "--name", "Head office", "--address", ""},
			[]string{`PUT ` + op + `/sites/hq-1?basedOn=3 {"latitude":51.5,"longitude":-0.12,"name":"Head office","timezone":"Europe/London"}`},
		},
		{[]string{"sites", "delete", "hq-1"}, []string{"DELETE " + op + "/sites/hq-1?basedOn=3"}},
		{[]string{"buildings", "create", "hq-1", "--name", "B"}, []string{`POST ` + op + `/sites/hq-1/buildings {"name":"B"}`}},
		{[]string{"buildings", "update", "a-1", "--name", "Tower"}, []string{`PUT ` + op + `/buildings/a-1?basedOn=2 {"name":"Tower"}`}},
		{[]string{"buildings", "delete", "a-1", "--based-on", "7"}, []string{"DELETE " + op + "/buildings/a-1?basedOn=7"}},
		{
			[]string{"floors", "create", "a-1", "--name", "L2", "--ordinal", "2"},
			[]string{`POST ` + op + `/buildings/a-1/floors {"name":"L2","ordinal":2}`},
		},
		{[]string{"floors", "update", "l1-1", "--ordinal", "-1"}, []string{`PUT ` + op + `/floors/l1-1?basedOn=5 {"name":"L1","ordinal":-1}`}},
		{[]string{"floors", "delete", "l1-1"}, []string{"DELETE " + op + "/floors/l1-1?basedOn=5"}},
		{[]string{"floors", "assign", "l1-1", "plan-1", "--current"}, []string{"PUT " + op + "/floors/l1-1/plans/plan-1?basedOn=5&current=true"}},
		{[]string{"floors", "unassign", "l1-1", "plan-1"}, []string{"DELETE " + op + "/floors/l1-1/plans/plan-1?basedOn=5"}},
	} {
		code, stdout, stderr := f.run(t, "", c.args...)
		if code != 0 {
			t.Fatalf("%v: %d %s %s", c.args, code, stdout, stderr)
		}
		var sent []string
		for len(f.requests) > 0 {
			r := <-f.requests
			line := r.method + " " + r.path
			if r.query != "" {
				line += "?" + r.query
			}
			if r.body != "" {
				line += " " + strings.TrimSpace(r.body)
			}
			if r.method == "GET" && r.path == op+"/places" && len(c.want) > 0 && c.want[0] != line {
				continue
			}
			sent = append(sent, line)
		}
		if strings.Join(sent, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%v sent\n%s\nwant\n%s", c.args, strings.Join(sent, "\n"), strings.Join(c.want, "\n"))
		}
	}
	for _, args := range [][]string{
		{"sites", "update", "nope", "--name", "X"},
		{"buildings", "delete", "nope"},
		{"floors", "assign", "nope", "p"},
	} {
		if code, _, stderr := f.run(t, "", args...); code == 0 || !strings.Contains(stderr, "there is no") {
			t.Errorf("%v: %d %s", args, code, stderr)
		}
		for len(f.requests) > 0 {
			<-f.requests
		}
	}
}
