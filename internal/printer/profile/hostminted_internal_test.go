package profile

import (
	"slices"
	"testing"
)

// A name in mmuModels that the catalogue does not carry, or carries as a tool
// changer, would give the load a slot no printer of that model reads.
func TestEveryMMUModelIsACatalogueModelWithOneHead(t *testing.T) {
	t.Parallel()

	for _, model := range mmuModels {
		at := slices.IndexFunc(modelDocs, func(doc ModelDoc) bool { return doc.Model == model })
		if at < 0 {
			t.Errorf("%s drives an MMU but is not in the catalogue", model)

			continue
		}

		if modelDocs[at].ToolChanger {
			t.Errorf("%s drives an MMU but is a tool changer", model)
		}
	}
}
