package bridge

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	domaincraft "github.com/DomainCraft/DomainCraft"
	"github.com/DomainCraft/DomainCraft/internal/appdir"
	"github.com/DomainCraft/DomainCraft/internal/fsutil"
)

// embeddedBridgeRel builds the path of a bundled bridge inside the embedded
// filesystem. All embedded-tree lookups use this one spelling.
func embeddedBridgeRel(entryPath string) string {
	return "bridges/" + filepath.ToSlash(entryPath)
}

// TryMaterializeEmbedded copies the embedded copy of an official bridge into its
// cache directory. It returns (true, nil) when the bridge is embedded and was
// materialized, (false, nil) when it is not embedded (caller should clone), and
// (false, err) on an IO failure.
//
// This is the offline fallback in the loader order (local path → embedded →
// remote → cache): an installed binary can generate code for an official bridge
// without contacting GitHub, because the bridge ships inside the binary.
func TryMaterializeEmbedded(entry RegistryEntry, opts *EnsureOptions) (bool, error) {
	if entry.Path == "" {
		return false, nil
	}
	rel := embeddedBridgeRel(entry.Path)
	if _, err := domaincraft.Bridges.ReadDir(rel); err != nil {
		return false, nil // not embedded in this binary
	}

	dst := CachePath(entry)
	// The cache may be attacker-controlled (a planted symlink would redirect
	// writes outside it), so check the whole path before creating anything.
	cacheRoot := appdir.UnionDir("bridges")
	_, err := fsutil.AbsPathWithin(cacheRoot, dst)
	if err == nil {
		err = fsutil.RefuseSymlinks(cacheRoot, dst)
	}
	if err != nil {
		return false, fmt.Errorf("materialize embedded bridge %q: %w", entry.ID, err)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil { //nolint:gosec // bridge cache dirs must stay readable across CLI runs
		return false, fmt.Errorf("create cache dir for embedded bridge %q: %w", entry.ID, err)
	}
	if err := writeFSDir(domaincraft.Bridges, rel, dst); err != nil {
		return false, fmt.Errorf("materialize embedded bridge %q: %w", entry.ID, err)
	}
	// Record metadata as for any cached checkout. The version comes from
	// bridge.yaml; there is no git commit/branch for an embedded copy.
	if err := WriteMeta(entry, newMetaFromCache(entry)); err != nil {
		warnOpts(opts, "could not record cache metadata for embedded bridge %q: %v", entry.ID, err)
	}
	return true, nil
}

// binaryBuildTimeFn is the build stamp of this binary, isolated as a seam so
// freshness tests can pin it without depending on how the test binary was
// built (same pattern as httpGetBodyFn).
var binaryBuildTimeFn = binaryBuildTime

// binaryBuildTime returns when this binary's embedded bridge tree came into
// existence, best effort:
//
//   - the vcs.time build setting — the commit time of the checkout the binary
//     was built from (release binaries built by CI carry it);
//   - else the timestamp in a pseudo-version module version
//     (vX.Y.Z-0.YYYYMMDDHHMMSS-hash, a plain `go build` of a checkout built
//     with -buildvcs=false);
//   - else the executable's own modification time (`go install module@vX.Y.Z`
//     stamps neither vcs settings nor a pseudo-version).
//
// The zero time means "no signal" (e.g. the WASM build, which has no
// executable file); embeddedCacheIsStale then keeps the legacy cache-first
// behaviour, so such builds behave predictably instead of guessing.
func binaryBuildTime() time.Time {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.time" {
				if tm, err := time.Parse(time.RFC3339, s.Value); err == nil {
					return tm
				}
			}
		}
		if tm, ok := pseudoVersionTime(bi.Main.Version); ok {
			return tm
		}
	}
	if exe, err := os.Executable(); err == nil {
		if info, err := os.Stat(exe); err == nil {
			return info.ModTime()
		}
	}
	return time.Time{}
}

// pseudoVersionTime extracts the commit timestamp from a Go pseudo-version
// (vX.Y.Z-0.YYYYMMDDHHMMSS-hash[+dirty]); the second false result covers
// clean tags, "(devel)", and anything malformed.
func pseudoVersionTime(version string) (time.Time, bool) {
	_, rest, ok := strings.Cut(version, "-0.")
	if !ok {
		return time.Time{}, false
	}
	stamp, _, ok := strings.Cut(rest, "-")
	if !ok || len(stamp) != 14 {
		return time.Time{}, false
	}
	tm, err := time.Parse("20060102150405", stamp)
	if err != nil {
		return time.Time{}, false
	}
	return tm, true
}

// embeddedCacheIsStale reports whether the cached copy of an embedded
// (official) bridge predates this binary and therefore must not shadow the
// embedded copy shipped in this binary.
//
// The embedded tree and the core are released as one matched pair, while a
// cache cloned (or materialized) by an older binary can lag it by whole
// releases — the reported failure was a pre-fix cache emitting the raw type
// `file` that only the new embedded type_mappings knew how to render.
// Cache-first resolution served that stale copy indefinitely because the
// 24h probe only warns in non-interactive runs.
//
// Freshness signal: CacheMeta.ClonedAt — rewritten only when content is
// acquired (clone, embedded materialization, applied update). LastCheckedAt
// is deliberately not used: a probe rewrites it even when the update was
// declined or the remote was unreachable, so it proves a check happened,
// not that the content is current. A cache acquired after this binary was
// built (e.g. refreshed via --update-bridges under this or a newer binary)
// is kept as-is, upstream-ahead content included. A missing or unreadable
// meta file proves nothing, so it counts as stale. An explicit pin always
// wins. With no build-time signal at all the legacy cache-first behaviour
// is kept (see binaryBuildTime).
func embeddedCacheIsStale(entry RegistryEntry) bool {
	if entry.Path == "" {
		return false // community/GitHub bridges have no embedded copy to prefer
	}
	if _, err := domaincraft.Bridges.ReadDir(embeddedBridgeRel(entry.Path)); err != nil {
		return false // not embedded in this binary (e.g. the deprecated monolith)
	}
	buildTime := binaryBuildTimeFn()
	if buildTime.IsZero() {
		return false
	}
	meta, err := ReadMeta(entry)
	if err != nil || meta == nil {
		return true
	}
	if meta.Pin != "" {
		return false
	}
	return meta.ClonedAt.Before(buildTime)
}

// writeFSDir copies every file in the embedded filesystem subtree rooted at
// root into the destination directory, preserving relative paths. Every target
// component is checked for symlinks before it is written.
func writeFSDir(fsys fs.FS, root, dst string) error {
	// os.Root confines every write to dst. RefuseSymlinks still rejects links
	// that stay inside the cache; Root additionally closes the window between
	// the check and the commit if a component is replaced concurrently.
	dir, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return fs.WalkDir(fsys, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(path, root)
		rel = strings.TrimPrefix(rel, "/")
		target := filepath.Join(dst, filepath.FromSlash(rel))
		_, err = fsutil.AbsPathWithin(dst, target)
		if err == nil {
			err = fsutil.RefuseSymlinks(dst, target)
		}
		if err != nil {
			return err
		}
		name := filepath.FromSlash(rel)
		if name == "" {
			return nil
		}
		if d.IsDir() {
			return dir.MkdirAll(name, 0o755)
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		return fsutil.AtomicWriteRoot(dir, name, data)
	})
}
