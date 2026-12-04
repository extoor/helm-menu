package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// deployed is one entry of `helm list -A -o json`.
type deployed struct {
	Name       string `json:"name"`
	Namespace  string `json:"namespace"`
	Chart      string `json:"chart"`
	AppVersion string `json:"app_version"`
	Status     string `json:"status"`
}

// helmJobs is how many helm processes FillImages and FillLatest run at once. Each helm process takes ~150-200 MB
// of memory: fine for the TUI on a workstation, too much for the --serve pod, which sets it to 1.
var helmJobs = 6

func helmOutput(ctx context.Context, args ...string) ([]byte, error) {
	return helmOutputEnv(ctx, nil, args...)
}

// helmOutputEnv runs helm with extra environment variables (KEY=value) on top of the process environment.
func helmOutputEnv(ctx context.Context, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "helm", args...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("helm %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, err
	}
	return out, nil
}

// FillInstalled sets Installed/AppVersion/Status from the cluster.
func FillInstalled(ctx context.Context, rels []Release) error {
	out, err := helmOutput(ctx, "list", "-A", "-a", "-o", "json")
	if err != nil {
		return err
	}
	var list []deployed
	if err := json.Unmarshal(out, &list); err != nil {
		return err
	}
	byKey := map[string]deployed{}
	for _, d := range list {
		byKey[d.Namespace+"/"+d.Name] = d
	}
	for i := range rels {
		d, ok := byKey[rels[i].Key()]
		if !ok {
			rels[i].Installed, rels[i].AppVersion, rels[i].Status = "", "", "not installed"
			continue
		}
		rels[i].Installed = chartVersion(d.Chart, rels[i].ChartBase())
		rels[i].AppVersion = d.AppVersion
		rels[i].Status = d.Status
	}
	return nil
}

var imageRefRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(?::[0-9]+)?(?:/[a-z0-9._-]+)*(?::[A-Za-z0-9._-]+)?(?:@sha256:[a-f0-9]{64})?$`)

var imageRe = regexp.MustCompile(`(?m)^\s*-?\s*image:\s*["']?([^"'\s]+)["']?`)

// FillImages reads the container images and rollout risks of every installed release from its manifest.
func FillImages(ctx context.Context, rels []Release) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, helmJobs)
	for i := range rels {
		if rels[i].Installed == "" {
			rels[i].Images, rels[i].Risks, rels[i].Workloads = nil, nil, nil
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out, err := helmOutput(ctx, "get", "manifest", rels[i].Name, "-n", rels[i].Namespace)
			if err != nil {
				return
			}
			seen := map[string]bool{}
			var imgs []string
			for _, m := range imageRe.FindAllStringSubmatch(string(out), -1) {
				if !imageRefRe.MatchString(m[1]) {
					continue // e.g. "image:" keys inside CRD schemas
				}
				if !seen[m[1]] {
					seen[m[1]] = true
					imgs = append(imgs, m[1])
				}
			}
			sort.Strings(imgs)
			rels[i].Images = imgs
			rels[i].Workloads = ManifestWorkloads(out, rels[i].Namespace)
			rels[i].Risks = RolloutRisks(out, rels[i].Namespace, kubectlPVCModes(ctx))
		}(i)
	}
	wg.Wait()
}

// chartVersion extracts the version from "<chart>-<version>".
func chartVersion(chart, base string) string {
	if strings.HasPrefix(chart, base+"-") {
		return chart[len(base)+1:]
	}
	if i := strings.LastIndex(chart, "-"); i >= 0 {
		return chart[i+1:]
	}
	return chart
}

// LatestVersion returns the newest chart version available for a release.
func LatestVersion(ctx context.Context, r Release) (string, error) {
	if r.IsOCI() {
		out, err := helmOutput(ctx, "show", "chart", r.Chart)
		if err != nil {
			return "", err
		}
		var meta struct {
			Version string `yaml:"version"`
		}
		if err := yaml.Unmarshal(out, &meta); err != nil {
			return "", err
		}
		return meta.Version, nil
	}
	out, err := helmOutput(ctx, "search", "repo", r.Chart, "-o", "json")
	if err != nil {
		return "", err
	}
	var res []struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return "", err
	}
	for _, x := range res {
		if x.Name == r.Chart {
			return x.Version, nil
		}
	}
	return "", fmt.Errorf("chart %s not found (helm repo add %s <url>?)", r.Chart, r.RepoName())
}

// FillLatest looks up latest versions in parallel.
func FillLatest(ctx context.Context, rels []Release) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, helmJobs)
	for i := range rels {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()
			v, err := LatestVersion(c, rels[i])
			rels[i].Latest = v
			if err != nil {
				rels[i].LatestErr = err.Error()
			} else {
				rels[i].LatestErr = ""
			}
		}(i)
	}
	wg.Wait()
}

// HasDiffPlugin reports whether the helm-diff plugin is installed.
func HasDiffPlugin(ctx context.Context) bool {
	out, err := helmOutput(ctx, "plugin", "list")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == "diff" {
			return true
		}
	}
	return false
}

// valuesArgs returns -f flags for the release values files.
func valuesArgs(r Release) []string {
	var out []string
	for _, v := range r.Values {
		out = append(out, "-f", v)
	}
	return out
}

// UpgradeArgs builds `helm upgrade --install ...` for the given target version.
func UpgradeArgs(r Release, version string) []string {
	args := []string{"upgrade", "--install", r.Name, r.Chart, "-n", r.Namespace}
	if r.CreateNamespace {
		args = append(args, "--create-namespace")
	}
	if version != "" {
		args = append(args, "--version", version)
	}
	args = append(args, valuesArgs(r)...)
	if r.Wait == nil || *r.Wait {
		timeout := r.Timeout
		if timeout == "" {
			timeout = "15m"
		}
		args = append(args, "--wait", "--timeout", timeout)
	}
	return append(args, r.Args...)
}

// DiffArgs builds `helm diff upgrade ...`.
func DiffArgs(r Release, version string) []string {
	args := []string{"diff", "upgrade", r.Name, r.Chart, "-n", r.Namespace, "--allow-unreleased", "--context", "3"}
	if version != "" {
		args = append(args, "--version", version)
	}
	args = append(args, valuesArgs(r)...)
	return append(args, r.Args...)
}

// exitCode returns the process exit code of err (0 for nil, -1 if unknown).
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return -1
}

// streamCommand runs a command in dir and sends every output line to lines.
// env is added to the inherited environment (nil: inherit only). It returns the exit error (nil on success).
func streamCommand(ctx context.Context, dir string, env []string, lines chan<- string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		pw.Close()
		return err
	}
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(done)
	}()
	err := cmd.Wait()
	pw.Close()
	<-done
	return err
}

// HookEnv is the environment given to pre/post steps, so a step can follow the chart version being installed,
// e.g. `helm show crds "$HELM_MENU_CHART" ${HELM_MENU_VERSION:+--version "$HELM_MENU_VERSION"}`.
// HELM_MENU_VERSION is the target chart version; empty when the chart default (latest) is used.
func HookEnv(r Release, version string) []string {
	return []string{
		"HELM_MENU_RELEASE=" + r.Name,
		"HELM_MENU_NAMESPACE=" + r.Namespace,
		"HELM_MENU_CHART=" + r.Chart,
		"HELM_MENU_VERSION=" + version,
	}
}
