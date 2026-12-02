package templates

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// VersionInfo describes one version of a template. Active marks the version
// served for new workspaces.
type VersionInfo struct {
	Version string `json:"version"`
	Image   string `json:"image"`
	Active  bool   `json:"active"`
}

// Versions returns every known version of a template, active first then newest
// first. It lets the portal show history and offer an explicit upgrade or
// rollback target.
func (c *Catalog) Versions(name string) ([]VersionInfo, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	versions, ok := c.versions[name]
	if !ok {
		return nil, fmt.Errorf("unknown template %q", name)
	}
	keys := make([]string, 0, len(versions))
	for version := range versions {
		keys = append(keys, version)
	}
	active := c.active[name]
	sort.Slice(keys, func(i, j int) bool {
		if (keys[i] == active) != (keys[j] == active) {
			return keys[i] == active
		}
		return compareVersions(keys[i], keys[j]) > 0
	})
	out := make([]VersionInfo, 0, len(keys))
	for _, version := range keys {
		t := versions[version]
		out = append(out, VersionInfo{
			Version: version,
			Image:   RewriteImageRegistryWithMap(t.Image, c.imageRegistry, c.imageRegistryMap),
			Active:  version == active,
		})
	}
	return out, nil
}

// ActiveVersion returns the version served for new workspaces.
func (c *Catalog) ActiveVersion(name string) (string, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, ok := c.templates[name]; !ok {
		return "", fmt.Errorf("unknown template %q", name)
	}
	return c.active[name], nil
}

// GetVersion returns a specific template version.
func (c *Catalog) GetVersion(name, version string) (*Template, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	versions, ok := c.versions[name]
	if !ok {
		return nil, fmt.Errorf("unknown template %q", name)
	}
	t, ok := versions[version]
	if !ok {
		return nil, fmt.Errorf("unknown version %q for template %q", version, name)
	}
	return t, nil
}

func compareVersions(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return -1
	}
	if b == "" {
		return 1
	}
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		av, aerr := strconv.Atoi(asAt(as, i))
		bv, berr := strconv.Atoi(asAt(bs, i))
		if aerr == nil && berr == nil {
			if av < bv {
				return -1
			}
			if av > bv {
				return 1
			}
			continue
		}
		return strings.Compare(a, b)
	}
	return strings.Compare(a, b)
}

func asAt(parts []string, i int) string {
	if i < len(parts) {
		return parts[i]
	}
	return "0"
}
