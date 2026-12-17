package composer

import (
	"fmt"
	"sort"
)

// Registry is the catalogue of blocks a flow may use. It is built explicitly
// at startup (no globals, no init-time registration).
type Registry struct {
	blocks map[string]Block
}

func NewRegistry() *Registry { return &Registry{blocks: map[string]Block{}} }

// Register adds a block. It rejects an empty or duplicate name and specs
// whose ports don't match their kind, so a malformed block fails at startup.
func (r *Registry) Register(b Block) error {
	s := b.Spec()
	if s.Name == "" {
		return fmt.Errorf("register block: empty name")
	}
	if _, dup := r.blocks[s.Name]; dup {
		return fmt.Errorf("register block %q: already registered", s.Name)
	}
	switch s.Kind {
	case KindSource:
		if s.In != "" || s.Out == "" {
			return fmt.Errorf("register block %q: a source needs an output port and no input", s.Name)
		}
	case KindMapper:
		if s.In == "" || s.Out == "" {
			return fmt.Errorf("register block %q: a mapper needs input and output ports", s.Name)
		}
	case KindTarget:
		if s.In == "" || s.Out != "" {
			return fmt.Errorf("register block %q: a target needs an input port and no output", s.Name)
		}
	default:
		return fmt.Errorf("register block %q: unknown kind %q", s.Name, s.Kind)
	}
	r.blocks[s.Name] = b
	return nil
}

func (r *Registry) Get(name string) (Block, bool) {
	b, ok := r.blocks[name]
	return b, ok
}

// List returns every block spec ordered by name (the canvas palette).
func (r *Registry) List() []Spec {
	out := make([]Spec, 0, len(r.blocks))
	for _, b := range r.blocks {
		out = append(out, b.Spec())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
