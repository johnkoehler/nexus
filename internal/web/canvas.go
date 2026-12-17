package web

import (
	"net/http"
	"strings"

	"nexus/internal/workflows"
)

// Canvas geometry (SVG user units). The SVG scales to its container, so these
// only set proportions. Boxes are generous and long chains wrap into rows (see
// layoutGraph) so the drawing fills a wide page rather than a thin strip.
const (
	boxW, boxH   = 320, 150
	gapX, gapY   = 190, 100
	padX, padY   = 40, 60
	perRow       = 3  // longest chain drawn on one row
	titleWrap    = 30 // characters per title line
	detailWrap   = 35
	maxTitleRows = 2
	maxDetRows   = 3
)

// canvasView is a Graph laid out for the SVG template. Layout lives in Go so
// the browser needs no JavaScript to draw it.
type canvasView struct {
	WorkflowID    string
	Width, Height int
	Nodes         []canvasNode
	Edges         []canvasEdge
}

type canvasNode struct {
	X, Y, W, H int
	Kind       string
	Title      []canvasLine
	Detail     []canvasLine
	Tooltip    string // full, unwrapped text
}

// canvasLine is one line of wrapped text at an absolute position.
type canvasLine struct {
	X, Y int
	Text string
}

type canvasEdge struct {
	X1, Y1, X2, Y2 int
	Label          string
	LabelX, LabelY int
	LabelAnchor    string // SVG text-anchor
}

// layoutGraph places nodes in graph order, left to right, wrapping long chains
// into rows that alternate direction (a serpentine) so the connector between
// rows is a short vertical line. Edges whose endpoints are unknown are dropped.
func layoutGraph(workflowID string, g workflows.Graph) canvasView {
	v := canvasView{WorkflowID: workflowID}
	n := len(g.Nodes)
	rows, cols := 1, max(n, 1)
	if n > perRow {
		rows = (n + perRow - 1) / perRow
		cols = (n + rows - 1) / rows
	}

	at := map[string]canvasNode{}
	for i, node := range g.Nodes {
		row, k := i/cols, i%cols
		col := k
		if row%2 == 1 {
			col = cols - 1 - k // odd rows run right to left
		}
		x, y := padX+col*(boxW+gapX), padY+row*(boxH+gapY)
		cn := canvasNode{X: x, Y: y, W: boxW, H: boxH, Kind: node.Kind, Tooltip: node.Title + "\n" + node.Detail}
		textX, ty := x+18, y+34
		for _, l := range wrap(node.Title, titleWrap, maxTitleRows) {
			cn.Title = append(cn.Title, canvasLine{textX, ty, l})
			ty += 22
		}
		ty += 8
		for _, l := range wrap(node.Detail, detailWrap, maxDetRows) {
			cn.Detail = append(cn.Detail, canvasLine{textX, ty, l})
			ty += 18
		}
		v.Nodes = append(v.Nodes, cn)
		at[node.ID] = cn
	}

	for _, e := range g.Edges {
		from, ok1 := at[e.From]
		to, ok2 := at[e.To]
		if !ok1 || !ok2 {
			continue
		}
		ce := canvasEdge{Label: e.Label, LabelAnchor: "middle"}
		switch {
		case from.Y == to.Y: // same row: side to side, either direction
			ce.Y1, ce.Y2 = from.Y+boxH/2, to.Y+boxH/2
			if to.X > from.X {
				ce.X1, ce.X2 = from.X+from.W, to.X
			} else {
				ce.X1, ce.X2 = from.X, to.X+to.W
			}
			ce.LabelX, ce.LabelY = (ce.X1+ce.X2)/2, ce.Y1-10
		default: // next row: straight down from the bottom to the top
			ce.X1, ce.X2 = from.X+from.W/2, to.X+to.W/2
			ce.Y1, ce.Y2 = from.Y+boxH, to.Y
			ce.LabelX, ce.LabelY, ce.LabelAnchor = ce.X1+12, (ce.Y1+ce.Y2)/2+5, "start"
		}
		v.Edges = append(v.Edges, ce)
	}
	v.Width = padX*2 + cols*boxW + (cols-1)*gapX
	v.Height = padY*2 + rows*boxH + (rows-1)*gapY
	return v
}

// wrap splits s into at most maxRows lines of at most width runes. It breaks
// at spaces where it can; a word longer than a line (a type name like
// "mockcrm.contact.to_canonical") is broken after its last '.', '_' or '/'
// that fits, else hard-cut. Overflow is cut with an ellipsis.
func wrap(s string, width, maxRows int) []string {
	var lines []string
	cur := ""
	flush := func() {
		if cur != "" {
			lines = append(lines, cur)
			cur = ""
		}
	}
	for _, word := range strings.Fields(s) {
		r := []rune(word)
		for len(r) > width {
			flush()
			cut := width
			for i := width - 1; i > 0; i-- {
				if r[i] == '.' || r[i] == '_' || r[i] == '/' {
					cut = i + 1
					break
				}
			}
			lines = append(lines, string(r[:cut]))
			r = r[cut:]
		}
		word = string(r)
		switch {
		case cur == "":
			cur = word
		case len([]rune(cur))+1+len([]rune(word)) <= width:
			cur += " " + word
		default:
			flush()
			cur = word
		}
	}
	flush()
	if len(lines) > maxRows {
		lines = lines[:maxRows]
		r := []rune(lines[maxRows-1])
		if len(r) >= width {
			r = r[:width-1]
		}
		lines[maxRows-1] = string(r) + "…"
	}
	return lines
}

// canvasPageView is the canvas screen: a list of workflows to pick from and
// the one selected, drawn large.
type canvasPageView struct {
	Items    []canvasItem
	Selected *canvasSelected // nil when there are no workflows
}

type canvasItem struct {
	ID, Source, Target string
	Composed           bool
	Active             bool
}

type canvasSelected struct {
	ID, Schema string
	Def        workflows.Definition
	Composed   bool
	Canvas     canvasView
}

func (s *Server) canvasFor(wf workflows.Workflow) canvasView {
	return layoutGraph(wf.ID(), workflows.GraphOf(wf))
}

// handleCanvas shows one workflow at a time: /canvas/{id}, or the first
// registered workflow at /canvas.
func (s *Server) handleCanvas(w http.ResponseWriter, r *http.Request) {
	var sel workflows.Workflow
	if id := r.PathValue("id"); id != "" {
		wf, ok := s.workflow(id)
		if !ok {
			http.NotFound(w, r)
			return
		}
		sel = wf
	} else if all := s.allWorkflows(); len(all) > 0 {
		sel = all[0]
	}

	var view canvasPageView
	for _, wf := range s.allWorkflows() {
		def := wf.Describe()
		_, composed := wf.(workflows.Grapher)
		view.Items = append(view.Items, canvasItem{
			ID: wf.ID(), Source: def.Source.System, Target: def.Target.System,
			Composed: composed, Active: sel != nil && wf.ID() == sel.ID(),
		})
	}
	if sel != nil {
		_, composed := sel.(workflows.Grapher)
		view.Selected = &canvasSelected{
			ID: sel.ID(), Schema: sel.Schema(), Def: sel.Describe(), Composed: composed, Canvas: s.canvasFor(sel),
		}
	}
	s.render(w, "canvas.html", view)
}
