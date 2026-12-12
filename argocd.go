package main

// Releases deployed by Argo CD. A release with `argocd: {application: <file>}` in helm.yaml is not installed with
// helm: its chart, version and values live in an Argo CD Application manifest next to helm.yaml, and helm-menu
// applies that manifest (kubectl apply --server-side) with targetRevision set to the chosen chart version, then waits
// until Argo CD has synced it and the application is healthy. Pre / post steps run as for helm releases.
// The state shown (installed version, status, images, workloads) comes from the Application in the cluster.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ArgoCDSpec is the `argocd:` block of a release in helm.yaml.
type ArgoCDSpec struct {
	Application string `yaml:"application"` // Application manifest, relative to the folder
	Wait        *bool  `yaml:"wait"`        // wait for Synced + Healthy at the target version (default true)
}

// argoManifest is what helm-menu reads from the Application manifest file.
type argoManifest struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		Source *struct {
			RepoURL        string `yaml:"repoURL"`
			Chart          string `yaml:"chart"`
			TargetRevision string `yaml:"targetRevision"`
		} `yaml:"source"`
		SyncPolicy struct {
			Automated *struct{} `yaml:"automated"`
		} `yaml:"syncPolicy"`
	} `yaml:"spec"`
}

var (
	targetRevisionRe = regexp.MustCompile(`(?m)^([ \t]*targetRevision:[ \t]*)(\S.*?)?[ \t]*(#.*)?$`)
	k8sNameRe        = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	chartVersionRe   = regexp.MustCompile(`^v?[0-9A-Za-z][0-9A-Za-z.+_-]{0,127}$`)
)

// IsArgoCD reports whether the release is deployed by an Argo CD Application.
func (r Release) IsArgoCD() bool { return r.ArgoCD != nil }

// ArgoFile is the absolute path of the Application manifest.
func (r Release) ArgoFile() string { return filepath.Join(r.Dir, r.ArgoCD.Application) }

// ArgoWait reports whether a run waits for the Application to be synced and healthy.
func (r Release) ArgoWait() bool { return r.ArgoCD.Wait == nil || *r.ArgoCD.Wait }

// loadArgoCD checks the Application manifest of a release and fills ArgoName / ArgoNamespace / ArgoAutomated.
func loadArgoCD(rel *Release) error {
	a := rel.ArgoCD
	if a.Application == "" || filepath.IsAbs(a.Application) || strings.Contains(a.Application, "..") {
		return fmt.Errorf("argocd.application must be a file in the folder, got %q", a.Application)
	}
	data, err := os.ReadFile(rel.ArgoFile())
	if err != nil {
		return fmt.Errorf("argocd.application: %w", err)
	}
	var m argoManifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("%s: %w", a.Application, err)
	}
	switch {
	case m.Kind != "Application" || !strings.HasPrefix(m.APIVersion, "argoproj.io/"):
		return fmt.Errorf("%s: not an Argo CD Application (kind %q, apiVersion %q)", a.Application, m.Kind, m.APIVersion)
	case !k8sNameRe.MatchString(m.Metadata.Name):
		return fmt.Errorf("%s: bad metadata.name %q", a.Application, m.Metadata.Name)
	case m.Spec.Source == nil || m.Spec.Source.Chart == "":
		return fmt.Errorf("%s: spec.source.chart is required (one Helm chart source; spec.sources is not supported)", a.Application)
	case m.Spec.Source.Chart != rel.ChartBase():
		return fmt.Errorf("%s: spec.source.chart %q, but helm.yaml says chart %s", a.Application, m.Spec.Source.Chart, rel.Chart)
	case len(targetRevisionRe.FindAllIndex(data, -1)) != 1:
		return fmt.Errorf("%s: needs exactly one targetRevision line", a.Application)
	}
	ns := m.Metadata.Namespace
	if ns == "" {
		ns = "argocd"
	}
	if !k8sNameRe.MatchString(ns) {
		return fmt.Errorf("%s: bad metadata.namespace %q", a.Application, ns)
	}
	rel.ArgoName, rel.ArgoNamespace, rel.ArgoAutomated = m.Metadata.Name, ns, m.Spec.SyncPolicy.Automated != nil
	return nil
}

// SetTargetRevision returns the manifest with its targetRevision set to version (comments and layout kept).
func SetTargetRevision(data []byte, version string) ([]byte, error) {
	if !chartVersionRe.MatchString(version) {
		return nil, fmt.Errorf("bad chart version %q", version)
	}
	locs := targetRevisionRe.FindAllSubmatchIndex(data, -1)
	if len(locs) != 1 {
		return nil, fmt.Errorf("needs exactly one targetRevision line, found %d", len(locs))
	}
	l := locs[0]
	var b []byte
	b = append(b, data[:l[3]]...) // up to and including "targetRevision: "
	b = append(b, version...)
	if l[6] >= 0 { // keep a trailing comment
		b = append(b, ' ')
		b = append(b, data[l[6]:l[7]]...)
	}
	return append(b, data[l[1]:]...), nil
}

// RenderApplication writes the Application manifest with targetRevision = version to out (mode 600).
func RenderApplication(r Release, version, out string) error {
	data, err := os.ReadFile(r.ArgoFile())
	if err != nil {
		return err
	}
	if version == "" {
		version = r.Version
	}
	if version == "" {
		return fmt.Errorf("no chart version: pin version in %s", DescriptorFile)
	}
	b, err := SetTargetRevision(data, version)
	if err != nil {
		return fmt.Errorf("%s: %w", r.ArgoCD.Application, err)
	}
	return os.WriteFile(out, b, 0o600)
}

// PinTargetRevision sets targetRevision in the Application manifest file itself.
func PinTargetRevision(path, version string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	b, err := SetTargetRevision(data, version)
	if err != nil {
		return err
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, st.Mode().Perm())
}

// argoApplyArgs / argoDiffArgs: server-side apply with helm-menu as the field manager, so fields that others own
// (Argo CD Image Updater's helm parameters) are left alone.
func argoApplyArgs(file string) []string {
	return []string{"apply", "--server-side", "--field-manager=helm-menu", "--force-conflicts", "-f", file}
}

func argoDiffArgs(file string) []string {
	return []string{"diff", "--server-side", "--field-manager=helm-menu", "--force-conflicts", "-f", file}
}

// shQuote quotes s for sh.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// argoWaitShell waits until the Application runs version, is synced and healthy.
func argoWaitShell(r Release, version, timeout string) string {
	obj := "application.argoproj.io/" + r.ArgoName
	w := func(path, want string) string {
		return fmt.Sprintf("kubectl -n %s wait %s --for=jsonpath=%s=%s --timeout=%s", shQuote(r.ArgoNamespace), shQuote(obj),
			shQuote("{"+path+"}"), shQuote(want), shQuote(timeout))
	}
	return strings.Join([]string{w(".status.sync.revision", version), w(".status.sync.status", "Synced"),
		w(".status.health.status", "Healthy")}, " && ")
}

// argoApp is what helm-menu reads from an Application in the cluster.
type argoApp struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		Source *struct {
			TargetRevision string `json:"targetRevision"`
		} `json:"source"`
	} `json:"spec"`
	Status struct {
		Sync struct {
			Status   string `json:"status"`
			Revision string `json:"revision"`
		} `json:"sync"`
		Health struct {
			Status string `json:"status"`
		} `json:"health"`
		Summary struct {
			Images []string `json:"images"`
		} `json:"summary"`
		Resources []struct {
			Kind      string `json:"kind"`
			Namespace string `json:"namespace"`
			Name      string `json:"name"`
		} `json:"resources"`
	} `json:"status"`
}

// argoStatus is the status column of an Argo CD release: "deployed" when synced and healthy (as helm says), else
// "argocd <sync>/<health>".
func argoStatus(a argoApp) string {
	if a.Status.Sync.Status == "Synced" && a.Status.Health.Status == "Healthy" {
		return "deployed"
	}
	s, h := a.Status.Sync.Status, a.Status.Health.Status
	if s == "" {
		s = "?"
	}
	if h == "" {
		h = "?"
	}
	return "argocd " + s + "/" + h
}

// applyArgoApp fills a release from its Application in the cluster.
func applyArgoApp(r *Release, a argoApp) {
	r.Installed = a.Status.Sync.Revision
	if r.Installed == "" && a.Spec.Source != nil {
		r.Installed = a.Spec.Source.TargetRevision
	}
	r.AppVersion, r.Status, r.Risks = "", argoStatus(a), nil
	seen := map[string]bool{}
	r.Images = nil
	for _, img := range a.Status.Summary.Images {
		if !seen[img] {
			seen[img] = true
			r.Images = append(r.Images, img)
		}
	}
	sort.Strings(r.Images)
	r.Workloads = nil
	for _, res := range a.Status.Resources {
		switch res.Kind {
		case "Deployment", "StatefulSet", "DaemonSet":
			r.Workloads = append(r.Workloads, Workload{Kind: res.Kind, Namespace: res.Namespace, Name: res.Name})
		}
	}
}

// fillArgoCD sets the state of the Argo CD releases from their Applications (one kubectl call per namespace).
func fillArgoCD(ctx context.Context, rels []Release) {
	byNS := map[string][]int{}
	for i := range rels {
		if rels[i].IsArgoCD() {
			byNS[rels[i].ArgoNamespace] = append(byNS[rels[i].ArgoNamespace], i)
		}
	}
	for ns, idx := range byNS {
		out, err := cmdOutput(ctx, "kubectl", "", nil, "kubectl", "-n", ns, "get", "applications.argoproj.io", "-o", "json")
		var list struct {
			Items []argoApp `json:"items"`
		}
		if err == nil {
			err = json.Unmarshal(out, &list)
		}
		apps := map[string]argoApp{}
		for _, a := range list.Items {
			apps[a.Metadata.Name] = a
		}
		for _, i := range idx {
			r := &rels[i]
			if err != nil {
				r.Installed, r.AppVersion, r.Status, r.Images, r.Workloads = "", "", "argocd: cannot read Applications", nil, nil
				lg("kubectl").Warn("cannot read Argo CD Applications", "namespace", ns, "release", r.Key(), "err", err)
				continue
			}
			a, ok := apps[r.ArgoName]
			if !ok {
				r.Installed, r.AppVersion, r.Status, r.Images, r.Workloads = "", "", "not installed", nil, nil
				continue
			}
			applyArgoApp(r, a)
		}
	}
}

// argoTarget is the chart version a run deploys: the chosen one, else the pinned one.
func argoTarget(r Release, a action) string {
	if a.version != "" {
		return a.version
	}
	return r.Version
}

// pinTargetRevisionIfNeeded sets targetRevision in the manifest file unless it already has that value.
func pinTargetRevisionIfNeeded(path, version string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	b, err := SetTargetRevision(data, version)
	if err != nil {
		return false, err
	}
	if string(b) == string(data) {
		return false, nil
	}
	return true, PinTargetRevision(path, version)
}

// argoStages are the previews of an Argo CD release: render the Application with the target version, diff it
// against the cluster. file is a private copy next to the run log.
func argoStages(r Release, a action, file string) []stage {
	v := argoTarget(r, a)
	return []stage{
		{name: "render Application, targetRevision " + dash(v), fn: func() error { return RenderApplication(r, v, file) }},
		{name: "diff Application", cmd: "kubectl", args: argoDiffArgs(file), diff: true},
	}
}

// argoRunStages apply the rendered Application and wait until Argo CD runs the target version, synced and healthy.
// The stage name starts with "upgrade" so the run knows the cluster may have changed from there on.
func argoRunStages(r Release, a action, file string, gate bool) []stage {
	st := []stage{{name: "upgrade: apply Application", cmd: "kubectl", args: argoApplyArgs(file), gate: gate}}
	timeout := r.Timeout
	if timeout == "" {
		timeout = "15m"
	}
	switch {
	case !r.ArgoWait():
		st = append(st, stage{name: "wait for Argo CD", note: "argocd.wait: false", state: stSkip})
	case !r.ArgoAutomated:
		st = append(st, stage{name: "wait for Argo CD", note: "no automated sync: sync the Application in Argo CD", state: stSkip})
	default:
		st = append(st, stage{name: "wait for Argo CD: " + argoTarget(r, a) + ", Synced, Healthy", shell: argoWaitShell(r, argoTarget(r, a), timeout)})
	}
	return st
}
