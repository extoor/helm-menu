package main

import (
	"context"
	"testing"
)

func TestHookEnvReachesShell(t *testing.T) {
	r := Release{ReleaseSpec: ReleaseSpec{Name: "traefik", Namespace: "traefik", Chart: "traefik/traefik"}}
	for _, tc := range []struct{ version, want string }{
		{"44.1.0", "traefik traefik traefik/traefik --version 44.1.0"},
		{"", "traefik traefik traefik/traefik"}, // chart default: no --version
	} {
		ch := make(chan string, 8)
		cmd := `echo $HELM_MENU_RELEASE $HELM_MENU_NAMESPACE $HELM_MENU_CHART ${HELM_MENU_VERSION:+--version "$HELM_MENU_VERSION"}`
		if err := streamCommand(context.Background(), t.TempDir(), HookEnv(r, tc.version), ch, "sh", "-c", cmd); err != nil {
			t.Fatal(err)
		}
		close(ch)
		if got := <-ch; got != tc.want {
			t.Errorf("version %q: got %q, want %q", tc.version, got, tc.want)
		}
	}
}
