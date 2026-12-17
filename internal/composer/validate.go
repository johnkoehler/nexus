package composer

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ValidationError lists every problem found, so the canvas can show them all
// at once rather than one per save attempt.
type ValidationError struct{ Problems []string }

func (e *ValidationError) Error() string {
	return "invalid flow: " + strings.Join(e.Problems, "; ")
}

// Validate checks a flow against the registry. A flow is valid when it is a
// single chain source -> mapper* -> target whose adjacent ports have equal
// types and whose required config is present. It performs no side effects.
func Validate(f Flow, reg *Registry) error {
	v := validator{}
	v.check(f, reg)
	if len(v.problems) == 0 {
		return nil
	}
	return &ValidationError{Problems: v.problems}
}

type validator struct{ problems []string }

func (v *validator) addf(format string, args ...any) {
	v.problems = append(v.problems, fmt.Sprintf(format, args...))
}

// flowIDPattern is "<target system>/<flow>", the workflow naming rule: lower
// case words so ids stay safe in URLs, cursor keys and run history.
var flowIDPattern = regexp.MustCompile(`^[a-z0-9_-]+/[a-z0-9_-]+$`)

func (v *validator) check(f Flow, reg *Registry) {
	if !flowIDPattern.MatchString(f.ID) {
		v.addf("flow id %q must look like <target>/<flow>, e.g. sapling/sync_contacts (lower case letters, digits, _ and -)", f.ID)
	}
	if len(f.Nodes) == 0 {
		v.addf("flow has no nodes")
		return
	}

	specs := map[string]Spec{} // node id -> spec
	var sources, targets []string
	for _, n := range f.Nodes {
		if n.ID == "" {
			v.addf("node with block %q has no id", n.Block)
			continue
		}
		if _, dup := specs[n.ID]; dup {
			v.addf("duplicate node id %q", n.ID)
			continue
		}
		b, ok := reg.Get(n.Block)
		if !ok {
			v.addf("node %q: unknown block %q", n.ID, n.Block)
			continue
		}
		s := b.Spec()
		specs[n.ID] = s
		switch s.Kind {
		case KindSource:
			sources = append(sources, n.ID)
		case KindTarget:
			targets = append(targets, n.ID)
		}
		for _, field := range s.Config {
			if field.Required && strings.TrimSpace(n.Config[field.Name]) == "" {
				v.addf("node %q: missing required config %q", n.ID, field.Name)
			}
		}
	}
	if len(sources) != 1 {
		v.addf("flow needs exactly one source, has %d", len(sources))
	}
	if len(targets) != 1 {
		v.addf("flow needs exactly one target, has %d", len(targets))
	}

	next := map[string]string{}
	incoming := map[string]int{}
	for _, e := range f.Edges {
		from, okFrom := specs[e.From]
		to, okTo := specs[e.To]
		if !okFrom || !okTo {
			v.addf("edge %s -> %s references an unknown node", e.From, e.To)
			continue
		}
		if e.From == e.To {
			v.addf("edge %s -> %s connects a node to itself", e.From, e.To)
			continue
		}
		if prev, dup := next[e.From]; dup {
			v.addf("node %q has more than one outgoing edge (to %q and %q); flows are linear", e.From, prev, e.To)
			continue
		}
		incoming[e.To]++
		if incoming[e.To] > 1 {
			v.addf("node %q has more than one incoming edge; flows are linear", e.To)
			continue
		}
		next[e.From] = e.To
		if from.Out == "" {
			v.addf("edge %s -> %s: %q (%s) has no output", e.From, e.To, e.From, from.Kind)
		} else if to.In == "" {
			v.addf("edge %s -> %s: %q (%s) has no input", e.From, e.To, e.To, to.Kind)
		} else if from.Out != to.In {
			v.addf("edge %s -> %s: type mismatch, %s outputs %s but %s expects %s", e.From, e.To, e.From, from.Out, e.To, to.In)
		}
	}

	// The chain must start at the source and visit every node exactly once.
	if len(sources) == 1 && len(v.problems) == 0 {
		seen, cur := 0, sources[0]
		for cur != "" && seen <= len(specs) {
			seen++
			cur = next[cur]
		}
		if seen != len(specs) {
			v.addf("nodes are not one connected chain from the source (reached %d of %d)", seen, len(specs))
		}
	}
}

// Problems is Validate flattened to display strings; nil when f is valid.
func Problems(f Flow, reg *Registry) []string {
	err := Validate(f, reg)
	if err == nil {
		return nil
	}
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve.Problems
	}
	return []string{err.Error()}
}
