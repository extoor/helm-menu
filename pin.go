package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var (
	nameLineRe    = regexp.MustCompile(`^(\s*)-\s+name:\s*["']?([^"'\s#]+)["']?`)
	versionLineRe = regexp.MustCompile(`^(\s*)version:\s*["']?[^"'\s#]*["']?(\s*#.*)?$`)
	chartLineRe   = regexp.MustCompile(`^(\s*)chart:`)
)

// PinVersion sets `version:` of the given release in a helm.yaml, editing only that line
// (comments and field order are kept). If the release has no version line, one is added
// right after its `chart:` line. Returns the previous version ("" if there was none).
func PinVersion(path, release, version string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(data), "\n")
	start, indent := -1, -1
	for i, l := range lines {
		if m := nameLineRe.FindStringSubmatch(l); m != nil {
			if start >= 0 {
				break // next release begins
			}
			if m[2] == release {
				start, indent = i, len(m[1])
			}
		}
	}
	if start < 0 {
		return "", fmt.Errorf("release %q not found in %s", release, path)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if m := nameLineRe.FindStringSubmatch(lines[i]); m != nil && len(m[1]) <= indent {
			end = i
			break
		}
	}
	chartAt := -1
	for i := start; i < end; i++ {
		if m := versionLineRe.FindStringSubmatch(lines[i]); m != nil {
			old := strings.Trim(strings.TrimSpace(strings.SplitN(strings.TrimSpace(lines[i]), ":", 2)[1]), `"'`)
			if j := strings.Index(old, "#"); j >= 0 {
				old = strings.TrimSpace(old[:j])
			}
			lines[i] = m[1] + "version: " + version + m[2]
			return old, os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
		}
		if chartAt < 0 && chartLineRe.MatchString(lines[i]) {
			chartAt = i
		}
	}
	if chartAt < 0 {
		return "", fmt.Errorf("release %q in %s has no chart line", release, path)
	}
	ind := chartLineRe.FindStringSubmatch(lines[chartAt])[1]
	lines = append(lines[:chartAt+1], append([]string{ind + "version: " + version}, lines[chartAt+1:]...)...)
	return "", os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
}
