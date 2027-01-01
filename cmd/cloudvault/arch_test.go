package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "cloudvault/"

var forbiddenPkgNames = map[string]bool{
	"utils":   true,
	"helpers": true,
	"common":  true,
	"shared":  true,
	"misc":    true,
	"base":    true,
}

// innerDomainPrefixes are packages in the inner layer per RULES.md §1.
// They MUST NOT import outer adapter packages.
var innerDomainPrefixes = []string{
	"internal/config",
	"internal/auth",
	"internal/storage",
	"internal/logbuf",
	"internal/fsatomic",
	"internal/assets",
	"internal/termstyle",
	"internal/rows",
	"internal/release",
}

// outerAdapterPrefixes are outer adapter packages per RULES.md §1.
var outerAdapterPrefixes = []string{
	"internal/api",
	"internal/cli",
	"internal/dashboard",
	"internal/diag",
	"internal/system",
	"internal/tailscale",
	"internal/tray",
	"internal/media",
	"internal/idempotency",
}

// forbiddenDirectDeps locks in adapter decoupling boundaries so removed
// cross-adapter imports cannot creep back in.
var forbiddenDirectDeps = map[string][]string{
	"internal/dashboard":   {"internal/api", "internal/auth", "internal/config"},
	"internal/diag":        {"internal/storage"},
	"internal/system":      {"internal/auth", "internal/tailscale"},
	"internal/media":       {"internal/api", "internal/storage", "internal/config", "internal/auth", "internal/diag"},
	"internal/idempotency": {"internal/api", "internal/storage", "internal/config", "internal/auth", "internal/diag"},
}

func matchesPkgPrefix(rel string, prefixes []string) bool {
	for _, p := range prefixes {
		if rel == p || strings.HasPrefix(rel, p+"/") {
			return true
		}
	}
	return false
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getting working directory: %v", err)
	}
	// cmd/cloudvault -> repo root
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

// TestArchitectureDAG enforces RULES.md §1 and §2:
//   - No top-level pkg/ directory.
//   - No forbidden generic package names under cmd/ or internal/.
//   - Inner domains never import outer adapters.
func TestArchitectureDAG(t *testing.T) {
	root := repoRoot(t)

	if _, err := os.Stat(filepath.Join(root, "pkg")); err == nil {
		t.Error("top-level pkg/ directory is forbidden by RULES.md §1")
	}

	fset := token.NewFileSet()
	for _, top := range []string{"cmd", "internal"} {
		base := filepath.Join(root, top)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if forbiddenPkgNames[d.Name()] {
					rel, _ := filepath.Rel(root, path) // best effort for error reporting
					t.Errorf("forbidden package directory %q (RULES.md §2)", rel)
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			relDir, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			relDir = filepath.ToSlash(relDir)

			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				t.Errorf("parsing imports of %s: %v", path, err)
				return nil
			}
			if forbiddenPkgNames[f.Name.Name] {
				t.Errorf("forbidden package name %q in %s (RULES.md §2)", f.Name.Name, path)
			}
			isInner := matchesPkgPrefix(relDir, innerDomainPrefixes)
			disallowed := forbiddenDirectDeps[relDir]
			if !isInner && len(disallowed) == 0 {
				return nil
			}
			for _, imp := range f.Imports {
				raw, err := strconv.Unquote(imp.Path.Value)
				if err != nil || !strings.HasPrefix(raw, modulePrefix) {
					continue
				}
				dep := strings.TrimPrefix(raw, modulePrefix)
				relFile, _ := filepath.Rel(root, path) // best effort for error reporting
				if isInner && matchesPkgPrefix(dep, outerAdapterPrefixes) {
					t.Errorf("DAG violation (RULES.md §1): inner package %s (%s) imports outer package %s", relDir, relFile, dep)
				}
				if len(disallowed) > 0 && matchesPkgPrefix(dep, disallowed) {
					t.Errorf("decoupling violation (RULES.md §1): %s (%s) must not import %s", relDir, relFile, dep)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", top, err)
		}
	}
}
