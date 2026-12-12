package providers

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoProviderIDsOutsideProviders: the engine, API and dashboard work from
// what providers declare (capabilities, fields, meters). Naming a provider
// id outside this package is how provider-specific code creeps back in.
func TestNoProviderIDsOutsideProviders(t *testing.T) {
	roots := []string{"../..", "../../../dashboard/app", "../../../dashboard/components", "../../../dashboard/lib"}
	var ids []string
	for id := range registry {
		if !strings.HasPrefix(id, "zz") { // test fakes
			ids = append(ids, id)
		}
	}
	for _, root := range roots {
		if _, err := os.Stat(root); err != nil {
			t.Fatalf("missing %s: %v", root, err)
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "providers", "testdata", "node_modules", ".next", "docs":
					if d.Name() != "providers" || strings.HasSuffix(filepath.ToSlash(path), "internal/providers") {
						return filepath.SkipDir
					}
				}
				return nil
			}
			ext := filepath.Ext(path)
			if strings.HasSuffix(path, "_test.go") || (ext != ".go" && ext != ".ts" && ext != ".tsx") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, id := range ids {
				for _, q := range []string{`"` + id + `"`, `'` + id + `'`, "`" + id + "`"} {
					if strings.Contains(string(b), q) {
						t.Errorf("%s names provider %s; use provider data instead", path, q)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
