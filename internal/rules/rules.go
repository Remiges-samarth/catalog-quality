// Package rules holds the published catalog quality rule set: versioned
// Rego files that the service evaluates and also serves as-is (GET
// /rules), so a Provider Node, a Discovery Service or a Consumer Node can
// run exactly the same rules and reach the same result without using this
// service at all.
package rules

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
)

//go:embed v1/*.rego
var embedded embed.FS

// Module is one Rego source file of the rule set.
type Module struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

// Load returns the rule set's Rego modules: from dir when it is set (to
// run a newer rule set without rebuilding), otherwise the embedded v1
// rules. Modules come back sorted by name so every caller sees them in
// the same order.
func Load(dir string) ([]Module, error) {
	var fsys fs.FS = embedded
	root := "v1"
	if dir != "" {
		fsys, root = os.DirFS(dir), "."
	}

	entries, err := fs.ReadDir(fsys, root)
	if err != nil {
		return nil, fmt.Errorf("rules: reading %s: %w", root, err)
	}

	var mods []Module
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rego") || strings.HasSuffix(e.Name(), "_test.rego") {
			continue
		}
		src, err := fs.ReadFile(fsys, path.Join(root, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("rules: reading %s: %w", e.Name(), err)
		}
		mods = append(mods, Module{Name: e.Name(), Source: string(src)})
	}
	if len(mods) == 0 {
		return nil, fmt.Errorf("rules: no .rego files in %s", root)
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].Name < mods[j].Name })
	return mods, nil
}
