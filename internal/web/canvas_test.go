package web

import (
	"strings"
	"testing"

	"nexus/internal/workflows"
)

func TestLayoutGraph(t *testing.T) {
	g := workflows.Graph{
		Nodes: []workflows.GraphNode{
			{ID: "a", Kind: workflows.NodeSource, Title: "src", Detail: "out: x"},
			{ID: "b", Kind: workflows.NodeMapper, Title: strings.Repeat("long", 20), Detail: "x → y"},
			{ID: "c", Kind: workflows.NodeTarget, Title: "dst", Detail: "in: y"},
		},
		Edges: []workflows.GraphEdge{{From: "a", To: "b", Label: "x"}, {From: "b", To: "c"}, {From: "b", To: "ghost"}},
	}
	v := layoutGraph("wf", g)

	if len(v.Nodes) != 3 || len(v.Edges) != 2 {
		t.Fatalf("nodes %d edges %d, want 3 and 2 (edge to unknown node dropped)", len(v.Nodes), len(v.Edges))
	}
	for i := 1; i < len(v.Nodes); i++ {
		if v.Nodes[i].X <= v.Nodes[i-1].X+v.Nodes[i-1].W {
			t.Errorf("node %d overlaps node %d", i, i-1)
		}
	}
	if last := v.Nodes[2]; last.X+last.W+padX != v.Width {
		t.Errorf("width %d does not fit the last node (right edge %d)", v.Width, last.X+last.W+padX)
	}
	if e := v.Edges[0]; e.X1 != v.Nodes[0].X+boxW || e.X2 != v.Nodes[1].X {
		t.Errorf("edge 0 = %+v, want it to join node 0's right side to node 1's left", e)
	}
	if n := []rune(v.Nodes[1].Title); len(n) > maxTitle || !strings.HasSuffix(v.Nodes[1].Title, "…") {
		t.Errorf("long title not truncated: %q", v.Nodes[1].Title)
	}
	if !strings.Contains(v.Nodes[1].Tooltip, strings.Repeat("long", 20)) {
		t.Error("tooltip lost the full title")
	}
}

func TestLayoutGraph_Empty(t *testing.T) {
	if v := layoutGraph("wf", workflows.Graph{}); v.Width < 0 || len(v.Nodes) != 0 {
		t.Errorf("empty graph = %+v", v)
	}
}
