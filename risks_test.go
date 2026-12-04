package main

import (
	"strings"
	"testing"
)

const riskManifest = `---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: app-pvc
spec:
  accessModes: [ReadWriteOnce]
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: app
spec:
  template:
    spec:
      volumes:
        - name: data
          persistentVolumeClaim:
            claimName: app-pvc
        - name: ext
          persistentVolumeClaim:
            claimName: external-rwx
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: safe
spec:
  strategy:
    type: Recreate
  template:
    spec:
      volumes:
        - name: data
          persistentVolumeClaim:
            claimName: app-pvc
`

func TestRolloutRisks(t *testing.T) {
	lookup := func(ns, name string) []string {
		if name == "external-rwx" {
			return []string{"ReadWriteMany"}
		}
		return nil
	}
	r := RolloutRisks([]byte(riskManifest), "ns", lookup)
	if len(r) != 1 || !strings.Contains(r[0], "Deployment app") || !strings.Contains(r[0], "app-pvc") {
		t.Fatalf("risks: %v", r)
	}
	// PVC not in the manifest, RWO in the cluster
	r = RolloutRisks([]byte(riskManifest), "ns", func(ns, name string) []string { return []string{"ReadWriteOnce"} })
	if len(r) != 2 {
		t.Fatalf("external RWO must be reported too: %v", r)
	}
}

func TestRiskKey(t *testing.T) {
	a := "Deployment app: RollingUpdate + ReadWriteOnce PVC app-pvc — make it Recreate in values (…)"
	if riskKey(a) != "Deployment app: RollingUpdate + ReadWriteOnce PVC app-pvc" {
		t.Fatal(riskKey(a))
	}
}
