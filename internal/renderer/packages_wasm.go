//go:build js && wasm

package renderer

import "github.com/DomainCraft/DomainCraft/internal/ir"

// resolvePackages in the browser cannot hit NuGet over the network, so the
// disk-path resolver delegates to the pinned fallback versions embedded in
// packages_fallback.json. Studio generation primarily goes through
// RenderMemory with caller/fallback packages (cmd/wasm-validator); this
// keeps the stub honest if disk Render is ever invoked under wasm.
func (r *Renderer) resolvePackages(project *ir.Project) map[string]string {
	return r.FallbackPackages(project)
}
