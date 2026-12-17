package web

import (
	"strings"
	"testing"
)

func TestFlattenJSON(t *testing.T) {
	got, err := flattenJSON(`{"id":"c1","n":3,"ok":true,"none":null,"notes":[],"tags":["a","b"],"Account":{"Name":"Acme"},"o":{}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		path, value string
		matchable   bool
	}{
		{"id", "c1", true}, {"n", "3", true}, {"ok", "true", false}, {"none", "null", false},
		{"notes", "[]", false}, {"tags[0]", "a", true}, {"tags[1]", "b", true},
		{"Account.Name", "Acme", true}, {"o", "{}", false},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d leaves %+v, want %d", len(got), got, len(want))
	}
	for i, w := range want {
		if got[i].Path != w.path || got[i].Value != w.value || got[i].Matchable != w.matchable {
			t.Errorf("leaf %d = %+v, want %+v", i, got[i], w)
		}
	}
	if l, err := flattenJSON("  "); err != nil || l != nil {
		t.Errorf("blank document = %v, %v", l, err)
	}
	if _, err := flattenJSON("{nope"); err == nil {
		t.Error("expected an error for invalid JSON")
	}
}

func pairs(links []link, from, to []leaf) []string {
	var out []string
	for _, l := range links {
		out = append(out, from[l.From].Path+">"+to[l.To].Path)
	}
	return out
}

func TestInferLinks(t *testing.T) {
	mustFlat := func(s string) []leaf {
		l, err := flattenJSON(s)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	tests := []struct {
		name     string
		from, to string
		want     []string
	}{
		{"equal values", `{"email":"a@x.com"}`, `{"Email":"a@x.com"}`, []string{"email>Email"}},
		{"a name split into first and last", `{"name":"Ada Lovelace"}`, `{"First":"Ada","Last":"Lovelace"}`, []string{"name>First", "name>Last"}},
		{"parts joined into one value", `{"First":"Ada","Last":"Lovelace"}`, `{"name":"Ada Lovelace"}`, []string{"First>name", "Last>name"}},
		{"timestamps compare as instants", `{"updatedAt":"2026-12-14T08:00:00.000Z"}`, `{"at":"2026-12-14T08:00:00Z"}`, []string{"updatedAt>at"}},
		{"value inside a composite id", `{"System":"mockcrm","ID":"c1"}`, `{"ref":"mockcrm:c1"}`, []string{"System>ref", "ID>ref"}},
		{"an exact match beats containment", `{"company":"Acme","name":"Acme Corp"}`, `{"Company":"Acme"}`, []string{"company>Company"}},
		{"empty values never link", `{"a":"","b":null,"c":false}`, `{"x":"","y":null,"z":false}`, nil},
		{"single characters never link", `{"name":"Ada B"}`, `{"initial":"B"}`, nil},
		{"an email address is not a name", `{"email":"ada@example.com"}`, `{"first":"Ada"}`, nil},
		{"unrelated values", `{"a":"foo"}`, `{"b":"bar"}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, to := mustFlat(tt.from), mustFlat(tt.to)
			got := pairs(inferLinks(from, to), from, to)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("links = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBuildFieldMap_ContactRun(t *testing.T) {
	source := `{"id":"c1","name":"Ada Lovelace","email":"ada@example.com","company":"Analytical Engines Ltd","notes":[],"updatedAt":"2026-12-14T08:00:00.000Z"}`
	canonical := `{"SourceSystem":"mockcrm","ExternalID":"c1","FirstName":"Ada","LastName":"Lovelace","Email":"ada@example.com","Company":"Analytical Engines Ltd","SourceUpdatedAt":"2026-12-14T08:00:00Z"}`
	target := `{"FirstName":"Ada","LastName":"Lovelace","Email":"ada@example.com","NexusExternalId":"c1"}`

	v := buildFieldMap(source, canonical, target, [3]string{"Source", "Canonical", "Target"})
	if len(v.Columns[0].Pills) != 6 || len(v.Columns[1].Pills) != 7 || len(v.Columns[2].Pills) != 4 {
		t.Fatalf("pills = %d/%d/%d", len(v.Columns[0].Pills), len(v.Columns[1].Pills), len(v.Columns[2].Pills))
	}
	titles := map[string]bool{}
	for _, l := range v.Links {
		titles[l.Title] = true
	}
	for _, want := range []string{
		"name → FirstName", "name → LastName", "email → Email", "id → ExternalID",
		"updatedAt → SourceUpdatedAt", "company → Company",
		"FirstName → FirstName", "Email → Email", "ExternalID → NexusExternalId",
	} {
		if !titles[want] {
			t.Errorf("missing link %q; have %v", want, titles)
		}
	}
	if !strings.Contains(v.Counts, "source fields not carried forward") {
		t.Errorf("counts = %q", v.Counts)
	}
	// notes is empty and company never reaches the target: both are unlinked pills.
	for _, p := range v.Columns[0].Pills {
		if p.Path == "notes" && p.Linked {
			t.Error("an empty notes array must not look linked")
		}
	}
}

func TestBuildFieldMap_FailedAndMissingStages(t *testing.T) {
	v := buildFieldMap(`{"id":"c1"}`, "", "", [3]string{"S", "C", "T"})
	if v.Columns[1].Note == "" || v.Columns[2].Note == "" || len(v.Links) != 0 {
		t.Errorf("missing stages should show a note and no links: %+v", v)
	}
	if bad := buildFieldMap(`{nope`, "", "", [3]string{"S", "C", "T"}); !strings.Contains(bad.Columns[0].Note, "not valid JSON") {
		t.Errorf("invalid JSON note = %q", bad.Columns[0].Note)
	}
	if !buildFieldMap("", "", "", [3]string{}).Empty {
		t.Error("expected Empty for three blank payloads")
	}
}
