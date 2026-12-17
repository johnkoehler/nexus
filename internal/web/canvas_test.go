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
	if e := v.Edges[0]; e.X1 != v.Nodes[0].X+boxW || e.X2 != v.Nodes[1].X || e.Y1 != e.Y2 {
		t.Errorf("edge 0 = %+v, want it to join node 0's right side to node 1's left", e)
	}
	if got := v.Nodes[1].Title; len(got) != maxTitleRows || !strings.HasSuffix(got[maxTitleRows-1].Text, "…") {
		t.Errorf("long title not wrapped and cut to %d rows: %+v", maxTitleRows, got)
	}
	for _, l := range v.Nodes[1].Title {
		if len([]rune(l.Text)) > titleWrap {
			t.Errorf("title line %q exceeds %d runes", l.Text, titleWrap)
		}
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

func TestWrap(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		rows  int
		want  []string
	}{
		{"fits", "a short title", 20, 2, []string{"a short title"}},
		{"breaks at spaces", "one two three four", 9, 3, []string{"one two", "three", "four"}},
		{"breaks long words after separators", "mockcrm.contact.to_canonical", 12, 3, []string{"mockcrm.", "contact.to_", "canonical"}},
		{"hard-cuts when no separator fits", "abcdefghijkl", 5, 3, []string{"abcde", "fghij", "kl"}},
		{"cuts overflow", "aaaa bbbb cccc dddd", 4, 2, []string{"aaaa", "bbb…"}},
		{"empty", "", 10, 2, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := wrap(tt.in, tt.width, tt.rows)
			if len(got) != len(tt.want) {
				t.Fatalf("wrap = %q, want %q", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("line %d = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestLayoutGraph_WrapsLongChainsIntoASerpentine(t *testing.T) {
	var g workflows.Graph
	for i := range 5 {
		id := string(rune('a' + i))
		g.Nodes = append(g.Nodes, workflows.GraphNode{ID: id, Kind: workflows.NodeMapper, Title: id})
		if i > 0 {
			g.Edges = append(g.Edges, workflows.GraphEdge{From: string(rune('a' + i - 1)), To: id})
		}
	}
	v := layoutGraph("wf", g)

	// 5 nodes -> 2 rows of 3 columns; row 2 runs right to left.
	if v.Nodes[0].Y != v.Nodes[2].Y || v.Nodes[3].Y <= v.Nodes[2].Y {
		t.Fatalf("expected 3 nodes on row 1 then a second row: %+v", v.Nodes)
	}
	if !(v.Nodes[3].X > v.Nodes[4].X) || v.Nodes[3].X != v.Nodes[2].X {
		t.Errorf("row 2 should start under the end of row 1 and run leftwards: n2.X=%d n3.X=%d n4.X=%d", v.Nodes[2].X, v.Nodes[3].X, v.Nodes[4].X)
	}
	down := v.Edges[2] // c -> d
	if down.X1 != down.X2 || down.Y2 <= down.Y1 {
		t.Errorf("row change edge should be a vertical line down: %+v", down)
	}
	if left := v.Edges[3]; left.X2 >= left.X1 {
		t.Errorf("edge on the right-to-left row should point left: %+v", left)
	}
	for _, n := range v.Nodes {
		if n.X < 0 || n.X+n.W > v.Width || n.Y+n.H > v.Height {
			t.Errorf("node outside the canvas (%dx%d): %+v", v.Width, v.Height, n)
		}
	}
}
