package templates

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestResolveWorkspacePath(t *testing.T) {
	tmpl := &Template{
		WorkspacePath: "/home/{{ .Parameters.LDAP_USER }}",
		Parameters: []Parameter{{
			Name:    "LDAP_USER",
			Default: "alice",
		}},
	}

	path, err := tmpl.ResolveWorkspacePath(map[string]string{"LDAP_USER": "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/home/bob" {
		t.Fatalf("workspacePath = %q", path)
	}

	path, err = tmpl.ResolveWorkspacePath(nil)
	if err != nil {
		t.Fatal(err)
	}
	if path != "/home/alice" {
		t.Fatalf("default workspacePath = %q", path)
	}
}

func TestRenderUsesWorkspacePath(t *testing.T) {
	tmpl := &Template{
		Image:         "example/workspace:latest",
		WorkspacePath: "/home/{{ .Parameters.LDAP_USER }}",
		Parameters: []Parameter{{
			Name:    "LDAP_USER",
			Default: "alice",
		}},
		Pod: `
apiVersion: v1
kind: Pod
spec: {}
`,
	}
	params, err := tmpl.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	pod, err := tmpl.Render(Data{
		Name:           "app",
		PVCName:        "poddy-app",
		Parameters:     params,
		Storage:        "1Gi",
		AuthorizedKeys: "ssh-ed25519 AAAA test",
	})
	if err != nil {
		t.Fatal(err)
	}
	workspace := containerByName(pod.Spec.Containers, workspaceContainer)
	if workspace == nil {
		t.Fatal("workspace container missing")
	}
	if workspace.WorkingDir != "/home/alice" {
		t.Fatalf("workingDir = %q", workspace.WorkingDir)
	}
	if !hasVolumeMountPath(workspace.VolumeMounts, workspaceVolume, "/home/alice") {
		t.Fatalf("volumeMounts = %+v", workspace.VolumeMounts)
	}
}

func TestResolveWorkspacePathRejectsUnsafeValues(t *testing.T) {
	cases := map[string]string{
		"missing parameter": "/home/{{ .Parameters.MISSING }}",
		"relative":          "home/alice",
		"root":              "/",
		"traversal":         "/home/{{ .Parameters.LDAP_USER }}",
		"space":             "/home/alice smith",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			tmpl := &Template{WorkspacePath: raw}
			if _, err := tmpl.ResolveWorkspacePath(map[string]string{"LDAP_USER": "../etc"}); err == nil {
				t.Fatalf("expected %q to be rejected", raw)
			}
		})
	}
	if err := validateWorkspacePathTemplate("{{"); err == nil {
		t.Fatal("expected invalid template syntax to be rejected")
	}
	if _, err := normalizeWorkspacePath(""); err == nil {
		t.Fatal("expected an empty workspace path to be rejected")
	}
}

func hasVolumeMountPath(mounts []corev1.VolumeMount, name, path string) bool {
	for _, mount := range mounts {
		if mount.Name == name && mount.MountPath == path {
			return true
		}
	}
	return false
}

func TestRenderUsesIdentityWorkspaceUser(t *testing.T) {
	tmpl := &Template{
		Image:         "example/workspace:latest",
		HomePath:      "/home/{{ .Username }}",
		WorkspaceUser: "alice",
		Pod: `
apiVersion: v1
kind: Pod
spec: {}
`,
	}
	pod, err := tmpl.Render(Data{
		Name:           "app",
		PVCName:        "poddy-app",
		Storage:        "1Gi",
		AuthorizedKeys: "ssh-ed25519 AAAA test",
		Owner:          "alice@example.com",
		Username:       "alice",
		Email:          "alice@example.com",
		Region:         "eu",
	})
	if err != nil {
		t.Fatal(err)
	}
	workspace := containerByName(pod.Spec.Containers, workspaceContainer)
	if workspace == nil {
		t.Fatal("workspace container missing")
	}
	if workspace.WorkingDir != "/home/alice" {
		t.Fatalf("workingDir = %q", workspace.WorkingDir)
	}
	if !hasVolumeMountPath(workspace.VolumeMounts, workspaceVolume, "/home/alice") {
		t.Fatalf("volumeMounts = %+v", workspace.VolumeMounts)
	}
	want := map[string]string{
		"HOME":                   "/home/alice",
		"PODDY_WORKSPACE_USER":   "alice",
		"PODDY_WORKSPACE_UID":    "1000",
		"PODDY_WORKSPACE_GID":    "1000",
		"PODDY_WORKSPACE_GROUPS": "",
		"USER":                   "alice",
	}
	for _, env := range workspace.Env {
		if value, ok := want[env.Name]; ok {
			if env.Value != value {
				t.Fatalf("%s = %q, want %q", env.Name, env.Value, value)
			}
			delete(want, env.Name)
		}
	}
	for name := range want {
		t.Fatalf("missing env %s", name)
	}
}

func TestTemplateRejectsMismatchedHomePath(t *testing.T) {
	tmpl := &Template{
		Image:         "example/workspace:latest",
		WorkspacePath: "/home/dev",
		HomePath:      "/home/other",
		Pod:           "apiVersion: v1\nkind: Pod\nspec: {}\n",
	}
	if err := tmpl.validate(); err == nil {
		t.Fatal("expected mismatched workspacePath and homePath to be rejected")
	}
}
