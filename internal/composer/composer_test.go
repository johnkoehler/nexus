package composer

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

type stubBlock struct{ spec Spec }

func (s stubBlock) Spec() Spec { return s.spec }

func testRegistry(t *testing.T) *Registry {
	t.Helper()
	reg := NewRegistry()
	for _, s := range []Spec{
		{Name: "mockcrm.contacts.source", Kind: KindSource, System: "mockcrm", Out: "mockcrm.contact"},
		{Name: "mockcrm.contact.to_canonical", Kind: KindMapper, In: "mockcrm.contact", Out: "contact.v1"},
		{Name: "salesforce.contact.from_canonical", Kind: KindMapper, In: "contact.v1", Out: "salesforce.contact"},
		{Name: "salesforce.contact.target", Kind: KindTarget, System: "salesforce", In: "salesforce.contact",
			Config: []Field{{Name: "externalIdField", Required: true}}},
		{Name: "salesforce.leads.source", Kind: KindSource, System: "salesforce", Out: "salesforce.lead"},
	} {
		if err := reg.Register(stubBlock{s}); err != nil {
			t.Fatalf("register %s: %v", s.Name, err)
		}
	}
	return reg
}

func validFlow() Flow {
	return Flow{
		ID: "salesforce/sync_contacts",
		Nodes: []Node{
			{ID: "src", Block: "mockcrm.contacts.source"},
			{ID: "m1", Block: "mockcrm.contact.to_canonical"},
			{ID: "m2", Block: "salesforce.contact.from_canonical"},
			{ID: "dst", Block: "salesforce.contact.target", Config: map[string]string{"externalIdField": "Nexus_External_Id__c"}},
		},
		Edges: []Edge{{"src", "m1"}, {"m1", "m2"}, {"m2", "dst"}},
	}
}

func TestFlowJSONRoundTrip(t *testing.T) {
	want := validFlow()
	data, err := want.MarshalIndent()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseFlow(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip mismatch:\n got %+v\nwant %+v", got, want)
	}
}

func TestParseFlowRejectsUnknownFields(t *testing.T) {
	if _, err := ParseFlow([]byte(`{"id":"x","nodse":[]}`)); err == nil {
		t.Fatal("expected an error for an unknown field")
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Flow)
		want   string // substring of a problem; "" = valid
	}{
		{"valid", func(*Flow) {}, ""},
		{"empty", func(f *Flow) { *f = Flow{ID: "x"} }, "no nodes"},
		{"unknown block", func(f *Flow) { f.Nodes[1].Block = "nope" }, `unknown block "nope"`},
		{"duplicate node id", func(f *Flow) { f.Nodes[1].ID = "src" }, `duplicate node id "src"`},
		{"missing target", func(f *Flow) { f.Nodes = f.Nodes[:3]; f.Edges = f.Edges[:2] }, "exactly one target, has 0"},
		{"two sources", func(f *Flow) {
			f.Nodes = append(f.Nodes, Node{ID: "src2", Block: "salesforce.leads.source"})
		}, "exactly one source, has 2"},
		{"schema mismatch", func(f *Flow) { f.Edges[0] = Edge{"src", "m2"}; f.Edges[1] = Edge{"m2", "m1"} },
			"type mismatch"},
		{"missing required config", func(f *Flow) { f.Nodes[3].Config = nil }, `missing required config "externalIdField"`},
		{"edge to unknown node", func(f *Flow) { f.Edges[2] = Edge{"m2", "ghost"} }, "unknown node"},
		{"self edge", func(f *Flow) { f.Edges[1] = Edge{"m1", "m1"} }, "to itself"},
		{"branching", func(f *Flow) { f.Edges = append(f.Edges, Edge{"src", "m2"}) }, "more than one outgoing"},
		{"two inputs", func(f *Flow) { f.Edges = append(f.Edges, Edge{"src", "m1"}) }, "more than one"},
		{"disconnected", func(f *Flow) { f.Edges = f.Edges[:2] }, "not one connected chain"},
		{"edge out of target", func(f *Flow) { f.Edges[0] = Edge{"dst", "m1"} }, "has no output"},
	}
	reg := testRegistry(t)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := validFlow()
			tc.mutate(&f)
			err := Validate(f, reg)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("expected valid, got %v", err)
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("expected *ValidationError, got %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err, tc.want)
			}
		})
	}
}

func TestRegisterRejectsMalformedBlocks(t *testing.T) {
	tests := []struct {
		name string
		spec Spec
	}{
		{"empty name", Spec{Kind: KindSource, Out: "a"}},
		{"source with input", Spec{Name: "s", Kind: KindSource, In: "a", Out: "b"}},
		{"source without output", Spec{Name: "s", Kind: KindSource}},
		{"mapper without input", Spec{Name: "m", Kind: KindMapper, Out: "b"}},
		{"target with output", Spec{Name: "t", Kind: KindTarget, In: "a", Out: "b"}},
		{"unknown kind", Spec{Name: "x", Kind: "weird", In: "a", Out: "b"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := NewRegistry().Register(stubBlock{tc.spec}); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestRegisterRejectsDuplicateAndListIsSorted(t *testing.T) {
	reg := testRegistry(t)
	if err := reg.Register(stubBlock{Spec{Name: "mockcrm.contacts.source", Kind: KindSource, Out: "x"}}); err == nil {
		t.Fatal("expected duplicate registration to fail")
	}
	var names []string
	for _, s := range reg.List() {
		names = append(names, s.Name)
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] > names[i] {
			t.Fatalf("List not sorted: %v", names)
		}
	}
}

func TestValidateFlowID(t *testing.T) {
	reg := testRegistry(t)
	for id, ok := range map[string]bool{
		"sapling/sync_contacts": true, "a-b/c_d1": true,
		"": false, "nosplit": false, "Upper/case": false, "a/b/c": false, "has space/x": false,
	} {
		f := validFlow()
		f.ID = id
		if err := Validate(f, reg); (err == nil) != ok {
			t.Errorf("id %q: valid=%v, err=%v", id, err == nil, err)
		}
	}
}
