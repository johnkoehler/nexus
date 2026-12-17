package web

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The field-mapping tab draws, for one run, which field of the source payload
// ended up in which field of the canonical payload, and which of those in the
// target. Mappers are Go code with no declared lineage, so links are inferred
// from the values of that one run: equal values, or one value contained in the
// other (a name split into first and last, a company used as a customer name).
// It is an explanation of what happened, not a statement of the mapper's rules.

// leaf is one scalar (or empty container) of a flattened JSON document.
type leaf struct {
	Path, Value string
	// Matchable is false for values that would link by coincidence: empty
	// strings, null, empty containers and booleans.
	Matchable bool
}

// flattenJSON lists a JSON document's leaves in document order, with paths
// such as "Account.Name" and "notes[0]". An empty document gives no leaves.
func flattenJSON(doc string) ([]leaf, error) {
	if strings.TrimSpace(doc) == "" {
		return nil, nil
	}
	dec := json.NewDecoder(strings.NewReader(doc))
	dec.UseNumber()
	var out []leaf
	if err := walk(dec, "", &out); err != nil {
		return nil, err
	}
	return out, nil
}

func walk(dec *json.Decoder, path string, out *[]leaf) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch v := tok.(type) {
	case json.Delim:
		switch v {
		case '{':
			empty := true
			for dec.More() {
				empty = false
				keyTok, err := dec.Token()
				if err != nil {
					return err
				}
				key, _ := keyTok.(string)
				child := key
				if path != "" {
					child = path + "." + key
				}
				if err := walk(dec, child, out); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil { // closing }
				return err
			}
			if empty && path != "" {
				*out = append(*out, leaf{Path: path, Value: "{}"})
			}
		case '[':
			i := 0
			for dec.More() {
				if err := walk(dec, fmt.Sprintf("%s[%d]", path, i), out); err != nil {
					return err
				}
				i++
			}
			if _, err := dec.Token(); err != nil { // closing ]
				return err
			}
			if i == 0 {
				*out = append(*out, leaf{Path: path, Value: "[]"})
			}
		}
	case string:
		*out = append(*out, leaf{Path: path, Value: v, Matchable: strings.TrimSpace(v) != ""})
	case json.Number:
		*out = append(*out, leaf{Path: path, Value: v.String(), Matchable: true})
	case bool:
		*out = append(*out, leaf{Path: path, Value: strconv.FormatBool(v)})
	case nil:
		*out = append(*out, leaf{Path: path, Value: "null"})
	}
	return nil
}

// timeKey returns an instant-based key when s is a timestamp, so
// "…08:00:00.000Z" and "…08:00:00Z" count as the same value.
func timeKey(s string) (string, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return "", false
	}
	return "t:" + strconv.FormatInt(t.UnixNano(), 10), true
}

func valueKey(s string) string {
	if k, ok := timeKey(s); ok {
		return k
	}
	return s
}

// words lower-cases s and splits it into tokens on whitespace and the
// separators that join composite values (":", "/", ",", ";", "|"), so
// "mockcrm:c1" is ["mockcrm" "c1"]. "@", "." and "_" stay inside a token, so
// an email address is one word and never "contains" a first name.
func words(s string) []string {
	f := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(":/,;|()", r)
	})
	for i, w := range f {
		f[i] = strings.Trim(w, ".-")
	}
	return f
}

// containsWords reports whether needle appears in hay as a contiguous run of
// whole words. Single-character needles are ignored: they match by coincidence.
func containsWords(hay, needle []string) bool {
	if len(needle) == 0 || len(strings.Join(needle, "")) < 2 || len(needle) > len(hay) {
		return false
	}
	for i := 0; i+len(needle) <= len(hay); i++ {
		match := true
		for j := range needle {
			if hay[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// link joins field From of one column to field To of the next.
type link struct{ From, To int }

// inferLinks links each matchable field of to back to the fields of from that
// supplied it. An exact value match wins; only when there is none does it fall
// back to containment in either direction.
func inferLinks(from, to []leaf) []link {
	var links []link
	for t, tf := range to {
		if !tf.Matchable {
			continue
		}
		var exact, partial []int
		tk := valueKey(tf.Value)
		for f, ff := range from {
			if !ff.Matchable {
				continue
			}
			if valueKey(ff.Value) == tk {
				exact = append(exact, f)
				continue
			}
			if _, isTime := timeKey(ff.Value); isTime {
				continue
			}
			fw, tw := words(ff.Value), words(tf.Value)
			if containsWords(fw, tw) || containsWords(tw, fw) {
				partial = append(partial, f)
			}
		}
		pick := exact
		if len(pick) == 0 {
			pick = partial
		}
		for _, f := range pick {
			links = append(links, link{From: f, To: t})
		}
	}
	return links
}

// ---- layout ----

// Geometry (SVG user units); the SVG scales to its container.
const (
	fmColW   = 320
	fmGap    = 110
	fmRowH   = 34
	fmPillH  = 28
	fmHeadH  = 52
	fmPad    = 20
	fmPathMx = 24 // max runes of path before the value
	fmTextMx = 44 // max runes of path + value on a pill
)

var fmPalette = []string{"#2563eb", "#7c3aed", "#db2777", "#d97706", "#059669", "#0891b2", "#dc2626", "#65a30d"}

type fieldMapView struct {
	Width, Height int
	Columns       [3]fieldColumn
	Links         []fieldLinkView
	Counts        string
	// Empty is true when neither the source nor anything downstream could be parsed.
	Empty bool
}

type fieldColumn struct {
	Title string
	X     int
	Pills []fieldPill
	Note  string // shown when the column has no fields
}

type fieldPill struct {
	X, Y, W, H   int
	Path, Value  string // display text, already truncated
	Tooltip      string
	Color        string // outline colour; "" for fields no link touches
	Linked       bool
	TextX, TextY int
}

type fieldLinkView struct {
	D, Color, Title string
}

// buildFieldMap lays out the three payloads and the links between them.
// titles are the column headings. A payload that doesn't parse is shown as an
// empty column rather than failing the page.
func buildFieldMap(source, canonical, target string, titles [3]string) fieldMapView {
	docs := [3]string{source, canonical, target}
	var cols [3][]leaf
	var notes [3]string
	for i, d := range docs {
		l, err := flattenJSON(d)
		switch {
		case err != nil:
			notes[i] = "(payload is not valid JSON)"
		case len(l) == 0:
			notes[i] = []string{"(no source payload)", "(mapping did not succeed)", "(not pushed)"}[i]
		}
		cols[i] = l
	}

	v := fieldMapView{Empty: len(cols[0]) == 0 && len(cols[1]) == 0 && len(cols[2]) == 0}
	rows := 1
	for _, c := range cols {
		rows = max(rows, len(c))
	}
	v.Width = fmPad*2 + 3*fmColW + 2*fmGap
	v.Height = fmPad*2 + fmHeadH + rows*fmRowH

	colX := func(i int) int { return fmPad + i*(fmColW+fmGap) }
	pillY := func(i int) int { return fmPad + fmHeadH + i*fmRowH }

	links := [2][]link{inferLinks(cols[0], cols[1]), inferLinks(cols[1], cols[2])}

	// Colour: each source field that has links gets a palette colour; a canonical
	// field takes the colour of its first source, so a chain keeps one colour.
	srcColor := map[int]string{}
	next := 0
	for _, l := range links[0] {
		if _, ok := srcColor[l.From]; !ok {
			srcColor[l.From] = fmPalette[next%len(fmPalette)]
			next++
		}
	}
	canonColor := map[int]string{}
	for _, l := range links[0] {
		if _, ok := canonColor[l.To]; !ok {
			canonColor[l.To] = srcColor[l.From]
		}
	}
	tgtColor := map[int]string{}
	for _, l := range links[1] {
		if _, ok := tgtColor[l.To]; !ok {
			if c, ok := canonColor[l.From]; ok {
				tgtColor[l.To] = c
			} else {
				tgtColor[l.To] = "#64748b"
			}
		}
	}
	colors := [3]map[int]string{srcColor, canonColor, tgtColor}
	// A canonical field that feeds the target but has no source link still shows as linked.
	for _, l := range links[1] {
		if _, ok := canonColor[l.From]; !ok {
			canonColor[l.From] = "#64748b"
		}
	}

	for i := range cols {
		col := fieldColumn{Title: titles[i], X: colX(i), Note: notes[i]}
		for j, f := range cols[i] {
			path := truncateRunes(f.Path, fmPathMx)
			value := truncateRunes(f.Value, max(fmTextMx-len([]rune(path)), 8))
			c := colors[i][j]
			col.Pills = append(col.Pills, fieldPill{
				X: colX(i), Y: pillY(j), W: fmColW, H: fmPillH,
				Path: path, Value: value, Tooltip: f.Path + " = " + f.Value,
				Color: c, Linked: c != "", TextX: colX(i) + 10, TextY: pillY(j) + 18,
			})
		}
		v.Columns[i] = col
	}

	for stage, ls := range links {
		for _, l := range ls {
			x1 := colX(stage) + fmColW
			x2 := colX(stage + 1)
			y1 := pillY(l.From) + fmPillH/2
			y2 := pillY(l.To) + fmPillH/2
			dx := (x2 - x1) / 2
			color := colors[stage][l.From]
			if color == "" {
				color = "#64748b"
			}
			v.Links = append(v.Links, fieldLinkView{
				D:     fmt.Sprintf("M%d %d C%d %d %d %d %d %d", x1, y1, x1+dx, y1, x2-dx, y2, x2, y2),
				Color: color,
				Title: cols[stage][l.From].Path + " → " + cols[stage+1][l.To].Path,
			})
		}
	}

	unusedSrc := 0
	for j := range cols[0] {
		if cols[0][j].Matchable && srcColor[j] == "" {
			unusedSrc++
		}
	}
	v.Counts = fmt.Sprintf("%d source, %d canonical and %d target fields; %d links; %d source fields not carried forward",
		len(cols[0]), len(cols[1]), len(cols[2]), len(v.Links), unusedSrc)
	return v
}

func truncateRunes(s string, n int) string {
	r := []rune(strings.ReplaceAll(s, "\n", " "))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}
