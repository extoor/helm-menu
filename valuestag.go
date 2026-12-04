package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var leadVersionRe = regexp.MustCompile(`^(v?)(\d+(?:\.\d+)*)(.*)$`)

// NewTag replaces the version part of tag with appVersion, keeping the "v" style and the
// variant suffix: ("2.0.2-slim", "2.5.0") -> "2.5.0-slim". ok=false if tag has no version.
func NewTag(tag, appVersion string) (string, bool) {
	m := leadVersionRe.FindStringSubmatch(tag)
	if m == nil {
		return "", false
	}
	return m[1] + strings.TrimPrefix(appVersion, "v") + m[3], true
}

// versionLess compares dotted numeric versions ("v" prefix and suffixes ignored).
func versionLess(a, b string) bool {
	pa, pb := nums(a), nums(b)
	for i := 0; i < max(len(pa), len(pb)); i++ {
		x, y := 0, 0
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func nums(v string) []int {
	m := leadVersionRe.FindStringSubmatch(v)
	if m == nil {
		return nil
	}
	var out []int
	for _, p := range strings.Split(m[2], ".") {
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out
}

// TagChange describes an image tag edit in a values file.
type TagChange struct {
	File     string // absolute path
	Line     int    // 0-based
	Old, New string
	orig     []byte
}

// AppImageUpgrade finds the `tag:` line with the running app image tag in the release
// values files and returns the edit to the chart's app version (only an upgrade).
func AppImageUpgrade(r Release) (*TagChange, error) {
	main := r.MainImages()
	if !r.ImageMismatch() || len(main) == 0 {
		return nil, nil
	}
	_, cur := imageName(main[0])
	nt, ok := NewTag(cur, r.AppVersion)
	if !ok || !versionLess(cur, r.AppVersion) {
		return nil, nil // not a version tag, or the chart default is not newer
	}
	lineRe := regexp.MustCompile(`^(\s*tag:\s*)(["']?)` + regexp.QuoteMeta(cur) + `(["']?)(\s*(?:#.*)?)$`)
	var found *TagChange
	for _, v := range r.Values {
		path := filepath.Join(r.Dir, v)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for i, l := range strings.Split(string(data), "\n") {
			if lineRe.MatchString(l) {
				if found != nil {
					return nil, fmt.Errorf("tag %s appears more than once in values", cur)
				}
				found = &TagChange{File: path, Line: i, Old: cur, New: nt}
			}
		}
	}
	return found, nil
}

// Apply rewrites the one tag line in place.
func (c *TagChange) Apply() error {
	return c.swap(c.Old, c.New)
}

// Revert puts the old tag back on that one line, leaving the rest of the file (and any
// other edits made meanwhile) untouched. No-op if the line no longer carries the new tag.
func (c *TagChange) Revert() error {
	err := c.swap(c.New, c.Old)
	if err == errLineChanged {
		return nil
	}
	return err
}

var errLineChanged = fmt.Errorf("tag line changed meanwhile")

func (c *TagChange) swap(from, to string) error {
	data, err := os.ReadFile(c.File)
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	re := regexp.MustCompile(`^(\s*tag:\s*["']?)` + regexp.QuoteMeta(from) + `(["']?\s*(?:#.*)?)$`)
	idx := -1
	if c.Line < len(lines) && re.MatchString(lines[c.Line]) {
		idx = c.Line
	} else { // the file was edited: find the line again
		for i, l := range lines {
			if re.MatchString(l) {
				if idx >= 0 {
					return fmt.Errorf("tag %s appears more than once in %s", from, c.File)
				}
				idx = i
			}
		}
	}
	if idx < 0 {
		return errLineChanged
	}
	c.Line = idx
	lines[idx] = re.ReplaceAllString(lines[idx], "${1}"+to+"${2}")
	return os.WriteFile(c.File, []byte(strings.Join(lines, "\n")), 0o644)
}
