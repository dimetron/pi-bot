// Package mascot names the avatars of agents on the managed kagent (Google
// ADK) runtime: one of a fixed set of shapes in one of a fixed set of
// colours, written as "<shape>/<colour>" and stored in the pi-bot/avatar label
// as "<shape>.<colour>" (see ToLabel). The frontend draws them (frontend/mascot.js); this package owns the lists,
// validation and the default an agent gets before anyone picks one.
package mascot

import (
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
)

// Shapes and Colours are in display order. Appending is safe; reordering or
// removing changes every agent's default.
var (
	Shapes  = []string{"round", "pill", "squircle", "hex", "triangle", "shield", "flower", "star4", "splat", "gourd"}
	Colours = []string{"teal", "green", "blue", "purple", "pink", "red", "orange", "brown"}
)

// Options is what the avatar picker offers.
type Options struct {
	Shapes  []string `json:"shapes"`
	Colours []string `json:"colours"`
}

// All returns the picker options.
func All() Options {
	return Options{Shapes: slices.Clone(Shapes), Colours: slices.Clone(Colours)}
}

// Validate accepts "" (use the default) or "<shape>/<colour>" from the lists.
func Validate(v string) error {
	if v == "" {
		return nil
	}
	shape, colour, ok := strings.Cut(v, "/")
	if !ok || !slices.Contains(Shapes, shape) || !slices.Contains(Colours, colour) {
		return fmt.Errorf("avatar %q is not <shape>/<colour> (shapes: %s; colours: %s)",
			v, strings.Join(Shapes, ", "), strings.Join(Colours, ", "))
	}
	return nil
}

// Default is the avatar of an agent without a valid choice: FNV-1a 32 over
// "namespace/name", shape = h mod len(Shapes), colour = (h / len(Shapes)) mod
// len(Colours). TestDefault pins a few values.
func Default(namespace, name string) string {
	h := fnv.New32a()
	h.Write([]byte(namespace + "/" + name))
	n := h.Sum32()
	s := uint32(len(Shapes))
	return Shapes[n%s] + "/" + Colours[(n/s)%uint32(len(Colours))]
}

// Resolve is the avatar to draw: the stored one if valid, else the default.
func Resolve(stored, namespace, name string) string {
	if stored != "" && Validate(stored) == nil {
		return stored
	}
	return Default(namespace, name)
}

// The avatar is stored in the pi-bot/avatar label on the Agent: kagent's
// UpdateAgent copies only spec and labels, so an annotation could be set once
// at create and never changed. Label values can't hold "/", so the label is
// "<shape>.<colour>".

// ToLabel converts "<shape>/<colour>" to the label value.
func ToLabel(v string) string { return strings.Replace(v, "/", ".", 1) }

// FromLabel converts a label value back to "<shape>/<colour>".
func FromLabel(l string) string { return strings.Replace(l, ".", "/", 1) }
