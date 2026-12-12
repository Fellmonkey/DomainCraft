package renderer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
)

// memoryBenchRenderer builds the same admin-chain renderer for the benchmark
// and the allocation budget. Warm-up before timing compiles the templates once,
// so both measure steady-state generation, not bridge loading.
func memoryBenchRenderer(tb testing.TB) (*Renderer, *ir.Project) {
	tb.Helper()
	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
	r, err := NewFromFS(fsys, []string{"admin"}, nil)
	if err != nil {
		tb.Fatal(err)
	}
	return r, memoryTestProject(tb)
}

func BenchmarkRenderMemory(b *testing.B) {
	r, project := memoryBenchRenderer(b)
	for range 10 {
		if _, err := r.RenderMemory(project, nil); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := r.RenderMemory(project, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// TestRenderMemoryAllocationBudget guards the buffer and context allocations
// on the browser-generation path. RenderMemory has no disk or rollback work,
// so its allocation count is stable enough for a CI gate.
func TestRenderMemoryAllocationBudget(t *testing.T) {
	r, project := memoryBenchRenderer(t)
	for range 10 {
		if _, err := r.RenderMemory(project, nil); err != nil {
			t.Fatal(err)
		}
	}
	got := testing.AllocsPerRun(10, func() {
		if _, err := r.RenderMemory(project, nil); err != nil {
			t.Fatal(err)
		}
	})
	// 13782 allocs/op local after console v4 (stage-4 runtime-config UI,
	// cookie migration, palette server search); was 11737 after v3, 7278
	// after v2, 5554 after v1, 3595 before the console. ~15% slack;
	// re-introducing per-call template parsing would add thousands.
	const budget = 16000
	t.Logf("RenderMemory/admin: %g allocs/op (budget %g)", got, float64(budget))
	if got > budget {
		t.Errorf("RenderMemory allocations = %g, budget = %g", got, float64(budget))
	}
}
