package k8s

import (
	"context"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"poddy/internal/sshca"
	"poddy/internal/templates"
)

func TestCreateUsesTemplateIdentityAndUser(t *testing.T) {
	catalog, err := templates.LoadSources([]templates.Source{{
		Name: "custom",
		Template: []byte(`
name: custom
displayName: Custom
description: Custom workspace
image: example/workspace:latest
workspacePath: "/home/{{ .Username }}"
workspaceUser: alice
workspaceUID: 2000
workspaceGID: 2001
fsGroup: 3000
supplementalGroups: [4000, 4001]
labels:
  example.com/team: platform
`),
		Pod: []byte(`
apiVersion: v1
kind: Pod
spec: {}
`),
	}})
	if err != nil {
		t.Fatal(err)
	}

	m := newTestManager()
	m.Templates = catalog
	m.DefaultTemplate = "custom"
	ca, err := sshca.Generate()
	if err != nil {
		t.Fatal(err)
	}
	m.SSHCA = ca
	ctx := context.Background()

	ws, err := m.Create(ctx, CreateRequest{
		Name:          "app",
		Owner:         "alice@example.com",
		OwnerUsername: "alice",
		OwnerEmail:    "alice@example.com",
		Region:        "eu",
		Labels:        map[string]string{"example.com/tenant": "acme"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ws.WorkspacePath != "/home/alice" {
		t.Fatalf("workspacePath = %q", ws.WorkspacePath)
	}
	if ws.WorkspaceUser != "alice" {
		t.Fatalf("workspaceUser = %q", ws.WorkspaceUser)
	}
	if ws.Labels["example.com/team"] != "platform" || ws.Labels["example.com/tenant"] != "acme" {
		t.Fatalf("workspace labels = %#v", ws.Labels)
	}
	keys, err := m.Client.CoreV1().Secrets("poddy").Get(ctx, sshKeysSecretName("app"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(keys.Data[sshKeysDataKey]), `principals="alice"`) {
		t.Fatalf("authorized keys do not use workspace user: %s", keys.Data[sshKeysDataKey])
	}

	pod, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if got := pod.Annotations[annotationWorkspaceUser]; got != "alice" {
		t.Fatalf("workspace user annotation = %q", got)
	}
	if got := pod.Annotations[annotationOwnerUsername]; got != "alice" {
		t.Fatalf("owner username annotation = %q", got)
	}
	if got := pod.Annotations[annotationOwnerEmail]; got != "alice@example.com" {
		t.Fatalf("owner email annotation = %q", got)
	}
	if got := pod.Annotations[annotationRegion]; got != "eu" {
		t.Fatalf("region annotation = %q", got)
	}
	if pod.Spec.SecurityContext == nil || pod.Spec.SecurityContext.FSGroup == nil || *pod.Spec.SecurityContext.FSGroup != 3000 {
		t.Fatalf("fsGroup = %#v", pod.Spec.SecurityContext)
	}
	if got := pod.Spec.SecurityContext.SupplementalGroups; len(got) != 2 || got[0] != 4000 || got[1] != 4001 {
		t.Fatalf("supplementalGroups = %#v", got)
	}
	container := containerByName(pod, ContainerName)
	if container == nil {
		t.Fatal("workspace container missing")
	}
	if container.WorkingDir != "/home/alice" {
		t.Fatalf("workingDir = %q", container.WorkingDir)
	}
	wantEnv := map[string]string{
		"PODDY_WORKSPACE_USER":   "alice",
		"PODDY_WORKSPACE_UID":    "2000",
		"PODDY_WORKSPACE_GID":    "2001",
		"PODDY_WORKSPACE_GROUPS": "4000,4001",
		"USER":                   "alice",
	}
	for _, env := range container.Env {
		if want, ok := wantEnv[env.Name]; ok && env.Value != want {
			t.Fatalf("%s = %q, want %q", env.Name, env.Value, want)
		}
		delete(wantEnv, env.Name)
	}
	for name := range wantEnv {
		t.Fatalf("missing env %s", name)
	}
}

func TestCreateRejectsInvalidIdentityLabels(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()
	if _, err := m.Create(ctx, CreateRequest{Name: "app", Labels: map[string]string{"poddy.io/owner": "x"}}); err == nil {
		t.Fatal("expected reserved label error")
	}
}

func TestCreateDefaultsWorkspaceUser(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()
	ws, err := m.Create(ctx, CreateRequest{Name: "app", OwnerUsername: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if ws.WorkspaceUser != "dev" {
		t.Fatalf("workspaceUser = %q", ws.WorkspaceUser)
	}
	pod, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if sc := pod.Spec.SecurityContext; sc == nil || sc.FSGroup == nil || *sc.FSGroup != 1000 {
		t.Fatalf("default fsGroup = %#v", sc)
	}
	if container := containerByName(pod, ContainerName); container == nil || container.WorkingDir != "/home/dev" {
		t.Fatalf("default workspace container = %#v", container)
	}
}
