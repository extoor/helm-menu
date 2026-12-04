package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// manifestObject is the part of a Kubernetes object we need for the risk checks.
type manifestObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		AccessModes []string `yaml:"accessModes"` // PersistentVolumeClaim
		Strategy    struct {
			Type string `yaml:"type"`
		} `yaml:"strategy"` // Deployment
		Template struct {
			Spec struct {
				Volumes []struct {
					PersistentVolumeClaim *struct {
						ClaimName string `yaml:"claimName"`
					} `yaml:"persistentVolumeClaim"`
				} `yaml:"volumes"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

// pvcModes looks up the access modes of a PVC that is not part of the manifest.
type pvcModes func(namespace, name string) []string

// RolloutRisks finds Deployments that would deadlock on a rolling update: strategy
// RollingUpdate (also the default) with a ReadWriteOnce(Pod) PVC — the new pod cannot attach
// the volume while the old pod holds it, and the old pod waits for the new one.
func RolloutRisks(manifest []byte, namespace string, lookup pvcModes) []string {
	var objs []manifestObject
	dec := yaml.NewDecoder(bytes.NewReader(manifest))
	for {
		var o manifestObject
		err := dec.Decode(&o)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			continue // not a k8s object we care about
		}
		objs = append(objs, o)
	}
	inManifest := map[string][]string{}
	for _, o := range objs {
		if o.Kind == "PersistentVolumeClaim" {
			inManifest[o.Metadata.Name] = o.Spec.AccessModes
		}
	}
	var risks []string
	for _, o := range objs {
		if o.Kind != "Deployment" {
			continue
		}
		strategy := o.Spec.Strategy.Type
		if strategy == "" {
			strategy = "RollingUpdate"
		}
		if strategy != "RollingUpdate" {
			continue
		}
		for _, v := range o.Spec.Template.Spec.Volumes {
			if v.PersistentVolumeClaim == nil {
				continue
			}
			claim := v.PersistentVolumeClaim.ClaimName
			modes, ok := inManifest[claim]
			if !ok && lookup != nil {
				modes = lookup(namespace, claim)
			}
			for _, m := range modes {
				if m == "ReadWriteOnce" || m == "ReadWriteOncePod" {
					risks = append(risks, fmt.Sprintf("Deployment %s: RollingUpdate + %s PVC %s — make it Recreate in values (key depends on the chart: strategy.type, updateStrategy.type, …)", o.Metadata.Name, m, claim))
					break
				}
			}
		}
	}
	sort.Strings(risks)
	return risks
}

// kubectlPVCModes reads spec.accessModes of an existing PVC.
func kubectlPVCModes(ctx context.Context) pvcModes {
	return func(namespace, name string) []string {
		out, err := exec.CommandContext(ctx, "kubectl", "-n", namespace, "get", "pvc", name,
			"-o", "jsonpath={.spec.accessModes[*]}").Output()
		if err != nil {
			return nil
		}
		return strings.Fields(string(out))
	}
}

// RenderedRisks renders the release with the current values (helm template, same chart version)
// and returns the rollout risks of what this upgrade would deploy.
func RenderedRisks(ctx context.Context, r Release, version string) ([]string, error) {
	args := []string{"template", r.Name, r.Chart, "-n", r.Namespace}
	if version != "" {
		args = append(args, "--version", version)
	}
	args = append(args, valuesArgs(r)...)
	args = append(args, r.Args...)
	cmd := exec.CommandContext(ctx, "helm", args...)
	cmd.Dir = r.Dir
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("helm template: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, err
	}
	return RolloutRisks(out, r.Namespace, kubectlPVCModes(ctx)), nil
}

// riskKey identifies a risk by Deployment and PVC (ignores the hint text).
func riskKey(risk string) string {
	if i := strings.Index(risk, " — "); i >= 0 {
		return risk[:i]
	}
	return risk
}
