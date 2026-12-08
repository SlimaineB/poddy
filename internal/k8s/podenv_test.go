package k8s

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"poddy/internal/templates"
)

func TestApplyExternalAuthEnvTargetsSidecars(t *testing.T) {
	pod := &corev1.Pod{
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{Name: ContainerName, WorkingDir: "/home/alice"},
				{Name: BrowserVSCodeContainer},
				{Name: JupyterLabContainer},
				{Name: "log"},
			},
		},
	}
	env := map[string]string{"GITEA_TOKEN": "secret"}
	applyExternalAuthEnv(pod, "demo", "https://portal.example", []templates.ExternalAuth{{ID: "gitea"}}, env)

	if got := envValue(pod, ContainerName, "GITEA_TOKEN"); got != "secret" {
		t.Fatalf("workspace GITEA_TOKEN = %q", got)
	}
	if got := envValue(pod, ContainerName, envGitAskpass); got != "/usr/local/bin/poddy-git-askpass" {
		t.Fatalf("workspace GIT_ASKPASS = %q", got)
	}
	for _, name := range []string{BrowserVSCodeContainer, JupyterLabContainer} {
		if got := envValue(pod, name, "GITEA_TOKEN"); got != "secret" {
			t.Fatalf("%s GITEA_TOKEN = %q", name, got)
		}
		if got := envValue(pod, name, envGitAskpass); got != "/home/alice/.local/bin/poddy-git-askpass" {
			t.Fatalf("%s GIT_ASKPASS = %q", name, got)
		}
		if got := envValue(pod, name, envPortalURL); got != "https://portal.example" {
			t.Fatalf("%s PODDY_PORTAL_URL = %q", name, got)
		}
		if got := envValue(pod, name, envWorkspaceName); got != "demo" {
			t.Fatalf("%s PODDY_WORKSPACE_NAME = %q", name, got)
		}
	}
	if got := envValue(pod, "log", "GITEA_TOKEN"); got != "" {
		t.Fatalf("unrelated container got auth env %q", got)
	}
}

func TestApplyExternalAuthEnvWithoutProviders(t *testing.T) {
	pod := &corev1.Pod{
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{Name: ContainerName, WorkingDir: "/home/alice"},
				{Name: BrowserVSCodeContainer},
				{Name: JupyterLabContainer},
			},
		},
	}
	applyExternalAuthEnv(pod, "demo", "https://portal.example", nil, nil)

	for _, name := range []string{ContainerName, BrowserVSCodeContainer, JupyterLabContainer} {
		if got := envValue(pod, name, envPortalURL); got != "https://portal.example" {
			t.Fatalf("%s PODDY_PORTAL_URL = %q", name, got)
		}
		if got := envValue(pod, name, envWorkspaceName); got != "demo" {
			t.Fatalf("%s PODDY_WORKSPACE_NAME = %q", name, got)
		}
		if got := envValue(pod, name, envGitAskpass); got != "" {
			t.Fatalf("%s GIT_ASKPASS = %q", name, got)
		}
	}
}
