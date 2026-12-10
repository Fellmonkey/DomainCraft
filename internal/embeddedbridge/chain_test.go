package embeddedbridge

import (
	"slices"
	"testing"
	"testing/fstest"
)

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"bridges/core/bridge.yaml":      {Data: []byte("name: core\n")},
		"bridges/mid/bridge.yaml":       {Data: []byte("name: mid\nextends: core\n")},
		"bridges/top/bridge.yaml":       {Data: []byte("name: top\nextends: mid\n")},
		"bridges/loop/bridge.yaml":      {Data: []byte("name: loop\nextends: loop\n")},
		"bridges/bad/bridge.yaml":       {Data: []byte("name: [unclosed\n")},
		"bridges/core/templates/x.tmpl": {Data: []byte("x")},
	}
}

func TestChainResolvesBaseFirstByNameAndPath(t *testing.T) {
	fsys := testFS()
	want := []string{"bridges/core", "bridges/mid", "bridges/top"}
	for _, ref := range []string{"top", "bridges/top", "top/"} {
		got, err := Chain(fsys, ref)
		if err != nil {
			t.Fatalf("Chain(%q): %v", ref, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("Chain(%q) = %v, want %v", ref, got, want)
		}
	}
}

func TestChainRejectsUnknownCycleAndMalformed(t *testing.T) {
	fsys := testFS()
	for _, ref := range []string{"", "  ", "nope", "loop", "bad", "../outside", "/abs"} {
		if _, err := Chain(fsys, ref); err == nil {
			t.Errorf("Chain(%q) succeeded, want error", ref)
		}
	}
}
