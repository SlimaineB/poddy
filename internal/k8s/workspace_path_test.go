package k8s

import (
	"context"
	"testing"

	"poddy/internal/templates"
)

func TestCreateUsesTemplateWorkspacePath(t *testing.T) {
	catalog, err := templates.LoadSources([]templates.Source{{
		Name: "custom",
		Template: []byte(`
name: custom
displayName: Custom
description: Custom workspace
image: example/workspace:latest
workspacePath: "/home/{{ .Parameters.LDAP_USER }}"
parameters:
  - name: LDAP_USER
    description: LDAP username
    default: alice
    type: string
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
	ctx := context.Background()

	ws, err := m.Create(ctx, CreateRequest{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if ws.WorkspacePath != "/home/alice" {
		t.Fatalf("workspacePath = %q", ws.WorkspacePath)
	}

	pod, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if got := pod.Annotations[annotationWorkspacePath]; got != "/home/alice" {
		t.Fatalf("workspacePath annotation = %q", got)
	}
	container := containerByName(pod, ContainerName)
	if container == nil {
		t.Fatal("workspace container missing")
	}
	if container.WorkingDir != "/home/alice" {
		t.Fatalf("workingDir = %q", container.WorkingDir)
	}
	for _, mount := range container.VolumeMounts {
		if mount.Name == "workspace" && mount.MountPath != "/home/alice" {
			t.Fatalf("workspace mountPath = %q", mount.MountPath)
		}
	}
}
