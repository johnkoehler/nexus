package web

import (
	"fmt"
	"net/http"

	"nexus/internal/workflows"
)

// Canvas geometry (SVG user units).
const (
	boxW, boxH = 200, 72
	gapX       = 70
	padX, padY = 16, 28
	maxTitle   = 26
	maxDetail  = 30
)

// canvasView is a Graph laid out left to right, ready for the SVG template.
// Layout lives in Go so the browser needs no JavaScript to draw it.
type canvasView struct {
	WorkflowID    string
	Width, Height int
	Nodes         []canvasNode
	Edges         []canvasEdge
}

type canvasNode struct {
	X, Y, W, H      int
	Kind            string
	Title, Detail   string // truncated for display
	Tooltip         string // full text
	TextX           int
	TitleY, DetailY int
}

type canvasEdge struct {
	X1, X2, Y int
	Label     string
	LabelX    int
	LabelY    int
}

// layoutGraph places nodes in a single row in graph order and routes each edge
// straight between its two nodes. Edges whose endpoints are unknown are dropped.
func layoutGraph(workflowID string, g workflows.Graph) canvasView {
	v := canvasView{WorkflowID: workflowID}
	at := map[string]canvasNode{}
	for i, n := range g.Nodes {
		x := padX + i*(boxW+gapX)
		cn := canvasNode{
			X: x, Y: padY, W: boxW, H: boxH, Kind: n.Kind,
			Title: truncate(n.Title, maxTitle), Detail: truncate(n.Detail, maxDetail),
			Tooltip: n.Title + "\n" + n.Detail,
			TextX:   x + 12, TitleY: padY + 28, DetailY: padY + 52,
		}
		v.Nodes = append(v.Nodes, cn)
		at[n.ID] = cn
	}
	for _, e := range g.Edges {
		from, ok1 := at[e.From]
		to, ok2 := at[e.To]
		if !ok1 || !ok2 {
			continue
		}
		y := from.Y + boxH/2
		v.Edges = append(v.Edges, canvasEdge{
			X1: from.X + from.W, X2: to.X, Y: y,
			Label: truncate(e.Label, 18), LabelX: (from.X + from.W + to.X) / 2, LabelY: y - 8,
		})
	}
	v.Width = padX*2 + len(g.Nodes)*boxW + max(len(g.Nodes)-1, 0)*gapX
	v.Height = padY*2 + boxH
	return v
}

// truncate shortens s to at most n runes, ending with an ellipsis.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return fmt.Sprintf("%s…", string(r[:n-1]))
}

type canvasPageView struct {
	Canvases []canvasView
}

func (s *Server) canvasFor(wf workflows.Workflow) canvasView {
	return layoutGraph(wf.ID(), workflows.GraphOf(wf))
}

func (s *Server) handleCanvas(w http.ResponseWriter, r *http.Request) {
	var view canvasPageView
	for _, wf := range s.workflows {
		view.Canvases = append(view.Canvases, s.canvasFor(wf))
	}
	s.render(w, "canvas.html", view)
}
