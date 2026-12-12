package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// DescriptorFile is the per-folder file that turns a folder into a menu entry.
const DescriptorFile = "helm.yaml"

// Descriptor is the content of <folder>/helm.yaml.
type Descriptor struct {
	Releases []ReleaseSpec `yaml:"releases"`
}

// ReleaseSpec describes how to install one Helm release.
type ReleaseSpec struct {
	Name            string   `yaml:"name"`
	Namespace       string   `yaml:"namespace"`
	Chart           string   `yaml:"chart"`   // repo/chart or oci://...
	Repo            string   `yaml:"repo"`    // URL of the helm repo of a repo/chart (used by --serve to add it)
	Version         string   `yaml:"version"` // pinned chart version (optional)
	Values          []string `yaml:"values"`  // relative to the folder; default: values.yml / values.yaml
	CreateNamespace bool     `yaml:"createNamespace"`
	Args            []string `yaml:"args"` // extra helm upgrade args
	Wait            *bool    `yaml:"wait"` // default true
	Timeout         string   `yaml:"timeout"`
	Pre             []Hook   `yaml:"pre"`  // shell steps before helm (secrets, CNPG, CRDs…)
	Post            []Hook   `yaml:"post"` // shell steps after helm
	// ArgoCD: the release is deployed by this Argo CD Application instead of helm (argocd.go)
	ArgoCD *ArgoCDSpec `yaml:"argocd"`
}

// Hook is a shell step run in the release folder (sh -c).
type Hook struct {
	Name string `yaml:"name"`
	Run  string `yaml:"run"`  // the change, e.g. kustomize build … | kubectl apply -f -
	Diff string `yaml:"diff"` // optional preview, e.g. kubectl diff; exit code 1 = "has changes"
}

// Release is a ReleaseSpec plus where it was found and what is in the cluster.
type Release struct {
	ReleaseSpec
	Folder string // folder name relative to root
	Dir    string // absolute folder path

	Installed  string // deployed chart version, "" if not installed
	AppVersion string
	Status     string
	Latest     string // latest chart version available
	LatestErr  string
	Images     []string   // container images in the deployed manifest
	Risks      []string   // e.g. RollingUpdate + ReadWriteOnce PVC (rollout deadlock)
	Workloads  []Workload // Deployments / StatefulSets / DaemonSets of the deployed manifest

	ArgoName      string // Argo CD releases: Application name and namespace (from the manifest)
	ArgoNamespace string
	ArgoAutomated bool // the Application syncs by itself (syncPolicy.automated)
}

// Workload is a controller of pods created by a release, with its readiness (filled by --serve).
type Workload struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Ready     int    `json:"ready"`
	Desired   int    `json:"desired"`
	Found     bool   `json:"found"`
}

// imageName splits "repo/path/name:tag@digest" into base name and tag.
func imageName(img string) (base, tag string) {
	if i := strings.Index(img, "@"); i >= 0 {
		img = img[:i]
	}
	if i := strings.LastIndex(img, ":"); i > strings.LastIndex(img, "/") {
		img, tag = img[:i], img[i+1:]
	}
	return filepath.Base(img), tag
}

// MainImages are the images named like the chart (the application itself). The release name
// is not used: e.g. a release "monitoring" of kube-prometheus-stack has appVersion = operator version.
func (r Release) MainImages() []string {
	var out []string
	for _, img := range r.Images {
		b, _ := imageName(img)
		if b == r.ChartBase() {
			out = append(out, img)
		}
	}
	return out
}

// ImageMismatch reports that the application image does not run the chart's app version
// (an image tag pinned in values overrides the chart default).
func (r Release) ImageMismatch() bool {
	main := r.MainImages()
	if r.AppVersion == "" || len(main) == 0 {
		return false
	}
	av := strings.TrimPrefix(r.AppVersion, "v")
	for _, img := range main {
		if _, tag := imageName(img); strings.Contains(strings.TrimPrefix(tag, "v"), av) {
			return false
		}
	}
	return true
}

// Key identifies a release in the cluster.
func (r Release) Key() string { return r.Namespace + "/" + r.Name }

// IsOCI reports whether the chart is an OCI reference.
func (r Release) IsOCI() bool { return strings.HasPrefix(r.Chart, "oci://") }

// RepoName returns the helm repo name for "repo/chart" charts.
func (r Release) RepoName() string {
	if r.IsOCI() {
		return ""
	}
	if i := strings.Index(r.Chart, "/"); i > 0 {
		return r.Chart[:i]
	}
	return ""
}

// ChartBase is the bare chart name (last path element).
func (r Release) ChartBase() string { return filepath.Base(r.Chart) }

// Missing is a folder with Helm values but without helm.yaml.
type Missing struct {
	Folder string
	Values []string
}

var valuesRe = regexp.MustCompile(`^values.*\.ya?ml$`)

// skipDir: folders that never hold releases.
func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "tools" || name == "logs"
}

// subdirs lists the folder names inside dir, without the skipped ones.
func subdirs(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && !skipDir(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func hasDescriptor(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, DescriptorFile))
	return err == nil
}

// Discover finds releases in <root>/<folder>/helm.yaml and, for a folder without helm.yaml (a group such as
// infra/ or apps/), in <root>/<group>/<folder>/helm.yaml. Folder is the path relative to root.
// A folder with values files but no helm.yaml is reported as Missing — at the top level, and inside a group
// only if that group has releases (so chart sources such as charts/<name>/values.yaml are not reported).
func Discover(root string) ([]Release, []Missing, []error) {
	top, err := subdirs(root)
	if err != nil {
		return nil, nil, []error{err}
	}
	var (
		rels []Release
		miss []Missing
		errs []error
	)
	load := func(rel string) bool {
		dir := filepath.Join(root, rel)
		if !hasDescriptor(dir) {
			return false
		}
		found, err := loadDescriptor(dir, rel, filepath.Join(dir, DescriptorFile))
		if err != nil {
			errs = append(errs, err)
		} else {
			rels = append(rels, found...)
		}
		return true
	}
	for _, name := range top {
		if load(name) {
			continue
		}
		if vals := valuesFiles(filepath.Join(root, name)); len(vals) > 0 {
			miss = append(miss, Missing{Folder: name, Values: vals})
			continue
		}
		inner, err := subdirs(filepath.Join(root, name))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var groupMiss []Missing
		groupHasReleases := false
		for _, sub := range inner {
			rel := name + "/" + sub
			if load(rel) {
				groupHasReleases = true
			} else if vals := valuesFiles(filepath.Join(root, rel)); len(vals) > 0 {
				groupMiss = append(groupMiss, Missing{Folder: rel, Values: vals})
			}
		}
		if groupHasReleases {
			miss = append(miss, groupMiss...)
		}
	}
	sort.Slice(rels, func(i, j int) bool {
		if rels[i].Folder != rels[j].Folder {
			return rels[i].Folder < rels[j].Folder
		}
		return rels[i].Name < rels[j].Name
	})
	return rels, miss, errs
}

func loadDescriptor(dir, folder, path string) ([]Release, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var d Descriptor
	if err := yaml.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("%s/%s: %w", folder, DescriptorFile, err)
	}
	var out []Release
	for i, s := range d.Releases {
		if s.Name == "" || s.Namespace == "" || s.Chart == "" {
			return nil, fmt.Errorf("%s/%s: release #%d needs name, namespace and chart", folder, DescriptorFile, i+1)
		}
		if len(s.Values) == 0 && s.ArgoCD == nil {
			s.Values = valuesFiles(dir) // an Argo CD release keeps its values in the Application
		}
		for j, h := range append(append([]Hook{}, s.Pre...), s.Post...) {
			if strings.TrimSpace(h.Run) == "" && strings.TrimSpace(h.Diff) == "" {
				return nil, fmt.Errorf("%s/%s: release %s hook #%d has neither run nor diff", folder, DescriptorFile, s.Name, j+1)
			}
		}
		rel := Release{ReleaseSpec: s, Folder: folder, Dir: dir}
		if s.ArgoCD != nil {
			if err := loadArgoCD(&rel); err != nil {
				return nil, fmt.Errorf("%s/%s: release %s: %w", folder, DescriptorFile, s.Name, err)
			}
		}
		out = append(out, rel)
	}
	return out, nil
}

func valuesFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && valuesRe.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}
