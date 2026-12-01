package k8s

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"poddy/internal/sshkeys"
	"poddy/internal/templates"
)

func envSecretRef(pod *corev1.Pod, containerName, name string) (string, string) {
	container := containerByName(pod, containerName)
	if container == nil {
		return "", ""
	}
	for _, item := range container.Env {
		if item.Name == name && item.ValueFrom != nil && item.ValueFrom.SecretKeyRef != nil {
			return item.ValueFrom.SecretKeyRef.Name, item.ValueFrom.SecretKeyRef.Key
		}
	}
	return "", ""
}

func newTestManager() *Manager {
	catalog, err := templates.Load("../templates/files")
	if err != nil {
		panic(err)
	}
	client := fake.NewClientset()
	installFakeController(client)
	return &Manager{
		Client:          client,
		Namespace:       "poddy",
		Templates:       catalog,
		DefaultTemplate: "base",
	}
}

func TestCreateWorkspace(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	ws, err := m.Create(ctx, CreateRequest{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if ws.Name != "app" || ws.Template != "base" || ws.Image != "ghcr.io/slimaineb/poddy-workspace-base:latest" {
		t.Fatalf("unexpected workspace: %+v", ws)
	}

	pod, err := m.Client.CoreV1().Pods("poddy").Get(ctx, PodName("app"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if pod.Labels[labelWorkspace] != "app" || pod.Labels[labelTemplate] != "base" {
		t.Fatalf("labels: %+v", pod.Labels)
	}
	container := pod.Spec.Containers[0]
	if container.Name != ContainerName {
		t.Fatalf("container = %q", container.Name)
	}
	if container.Image != "ghcr.io/slimaineb/poddy-workspace-base:latest" {
		t.Fatalf("image = %q", container.Image)
	}
	if len(container.Command) != 1 || container.Command[0] != "/usr/local/bin/poddy-ssh-start" {
		t.Fatalf("command = %v", container.Command)
	}
	if container.VolumeMounts[0].MountPath != WorkspacePath {
		t.Fatalf("mount path = %q", container.VolumeMounts[0].MountPath)
	}

	pvc, err := m.Client.CoreV1().PersistentVolumeClaims("poddy").Get(ctx, "poddy-app", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("pvc: %v", err)
	}
	if got := pvc.Spec.Resources.Requests.Storage().String(); got != "500Mi" {
		t.Fatalf("storage = %q", got)
	}
}

func TestCreateUsesAgentSidecar(t *testing.T) {
	m := newTestManager()
	m.AgentURL = "http://poddy-agent.poddy.svc:8091"
	m.AgentImage = "ghcr.io/slimaineb/poddy:test"
	m.AgentToken = func(workspace, owner string) (string, error) {
		if workspace != "app" {
			t.Fatalf("workspace = %q", workspace)
		}
		return "agent-token", nil
	}
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}

	workspace := containerByName(pod, ContainerName)
	if workspace == nil {
		t.Fatal("workspace container missing")
	}
	if got := envValue(pod, ContainerName, envAgentToken); got != "" {
		t.Fatalf("workspace agent token = %q, want empty", got)
	}
	if got := envValue(pod, ContainerName, envAgentSidecar); got != "true" {
		t.Fatalf("workspace agent sidecar marker = %q, want true", got)
	}
	if hasCapability(workspace, "SYS_RESOURCE") {
		t.Fatalf("workspace capabilities = %+v, want no added capabilities", workspace.SecurityContext.Capabilities)
	}

	agent := containerByName(pod, AgentContainerName)
	if agent == nil {
		t.Fatal("agent sidecar missing")
	}
	if agent.Image != m.AgentImage {
		t.Fatalf("agent image = %q, want %q", agent.Image, m.AgentImage)
	}
	if len(agent.Command) != 1 || agent.Command[0] != "/usr/local/bin/poddy-agent" {
		t.Fatalf("agent command = %v", agent.Command)
	}
	if got := envValue(pod, AgentContainerName, envAgentToken); got != "" {
		t.Fatalf("agent token leaked into pod spec: %q", got)
	}
	secretName, key := envSecretRef(pod, AgentContainerName, envAgentToken)
	if secretName != AgentTokenSecretName("app") || key != agentTokenSecretKey {
		t.Fatalf("agent token ref = %q/%q", secretName, key)
	}
	secret, err := m.Client.CoreV1().Secrets("poddy").Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(secret.Data[agentTokenSecretKey]) != "agent-token" {
		t.Fatalf("agent secret token = %q", secret.Data[agentTokenSecretKey])
	}
	if got := envValue(pod, AgentContainerName, envWorkspaceName); got != "app" {
		t.Fatalf("agent workspace = %q", got)
	}
	if got := envValue(pod, AgentContainerName, envAgentRefreshFile); got != agentTokenRefreshFile {
		t.Fatalf("agent refresh file = %q, want %q", got, agentTokenRefreshFile)
	}
	assertAgentTokenVolume(t, pod, "app")
	if agent.SecurityContext == nil || agent.SecurityContext.RunAsNonRoot == nil || !*agent.SecurityContext.RunAsNonRoot {
		t.Fatalf("agent security context = %+v", agent.SecurityContext)
	}
	if got := agent.Resources.Limits.Memory().String(); got != "256Mi" {
		t.Fatalf("agent memory limit = %q", got)
	}

	if _, err := m.Stop(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	state, err := m.State(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if !hasContainerSpec(state.Spec, AgentContainerName) {
		t.Fatal("agent sidecar missing from stopped state")
	}
	for _, container := range state.Spec.Containers {
		for _, env := range container.Env {
			if env.Name == envAgentToken && (env.Value != "" || env.ValueFrom == nil) {
				t.Fatalf("agent token leaked into stopped state: %+v", container)
			}
		}
	}

	if _, err := m.Start(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	restarted, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if got := envValue(restarted, AgentContainerName, envAgentToken); got != "" {
		t.Fatalf("restarted agent token leaked into pod spec: %q", got)
	}
	secretName, key = envSecretRef(restarted, AgentContainerName, envAgentToken)
	if secretName != AgentTokenSecretName("app") || key != agentTokenSecretKey {
		t.Fatalf("restarted agent token ref = %q/%q", secretName, key)
	}
	if err := m.Delete(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Client.CoreV1().Secrets("poddy").Get(ctx, secretName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("agent token secret still exists: %v", err)
	}
}

func TestCreateUsesMeshAgentSidecarWithoutToken(t *testing.T) {
	m := newTestManager()
	m.AgentImage = "ghcr.io/slimaineb/poddy:test"
	m.MeshControlURL = "https://mesh.example.com"
	m.MeshAuthKey = "tskey-auth-test"
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	agent := containerByName(pod, AgentContainerName)
	if agent == nil {
		t.Fatal("agent sidecar missing")
	}
	if got := envValue(pod, AgentContainerName, envMeshControlURL); got != m.MeshControlURL {
		t.Fatalf("mesh control url = %q", got)
	}
	if got := envValue(pod, AgentContainerName, envMeshAuthKey); got != m.MeshAuthKey {
		t.Fatalf("mesh auth key = %q", got)
	}
	if got := envValue(pod, AgentContainerName, envMeshStateDir); got != agentMeshStateDir {
		t.Fatalf("mesh state dir = %q", got)
	}
	mountedMeshState := false
	for _, mount := range agent.VolumeMounts {
		if mount.Name == workspaceVolumeName && mount.MountPath == agentMeshMountPath {
			mountedMeshState = true
		}
	}
	if !mountedMeshState {
		t.Fatalf("agent mesh state must persist on the workspace volume: %+v", agent.VolumeMounts)
	}
	workspaceVolumeOK := false
	for _, volume := range pod.Spec.Volumes {
		if volume.Name == workspaceVolumeName {
			workspaceVolumeOK = true
		}
	}
	if !workspaceVolumeOK {
		t.Fatalf("workspace volume missing: %+v", pod.Spec.Volumes)
	}
	if got := envValue(pod, AgentContainerName, envAgentToken); got != "" {
		t.Fatalf("agent token should not be set: %q", got)
	}
	for _, volume := range pod.Spec.Volumes {
		if volume.Name == agentTokenVolumeName {
			t.Fatalf("token volume should not be mounted in mesh mode")
		}
	}
	if agent.SecurityContext == nil || agent.SecurityContext.RunAsUser == nil || *agent.SecurityContext.RunAsUser != 1000 {
		t.Fatalf("mesh agent must run as the workspace UID: %+v", agent.SecurityContext)
	}
}

func TestCreateMeshTakesPrecedenceOverAgentTunnel(t *testing.T) {
	m := newTestManager()
	m.AgentImage = "ghcr.io/slimaineb/poddy:test"
	m.AgentURL = "http://127.0.0.1:8091"
	m.AgentToken = func(_, _ string) (string, error) { return "token", nil }
	m.MeshControlURL = "https://mesh.example.com"
	m.MeshAuthKey = "tskey-auth-test"
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if got := envValue(pod, AgentContainerName, envAgentURL); got != "" {
		t.Fatalf("agent tunnel URL must be empty when mesh is enabled: %q", got)
	}
	if got := envValue(pod, AgentContainerName, envMeshAuthKey); got != m.MeshAuthKey {
		t.Fatalf("mesh auth key = %q", got)
	}
	for _, volume := range pod.Spec.Volumes {
		if volume.Name == agentTokenVolumeName {
			t.Fatalf("agent token volume must not be mounted when mesh is enabled")
		}
	}
}

func TestCreateInWorkspaceMeshTakesPrecedenceOverAgentTunnel(t *testing.T) {
	m := newTestManager()
	m.AgentURL = "http://127.0.0.1:8091"
	m.AgentToken = func(_, _ string) (string, error) { return "token", nil }
	m.MeshControlURL = "https://mesh.example.com"
	m.MeshAuthKey = "tskey-auth-test"
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if got := envValue(pod, ContainerName, envAgentURL); got != "" {
		t.Fatalf("agent tunnel URL must be empty when mesh is enabled: %q", got)
	}
	if got := envValue(pod, ContainerName, envMeshAuthKey); got != m.MeshAuthKey {
		t.Fatalf("mesh auth key = %q", got)
	}
}

func TestCreateUsesInWorkspaceMeshAgent(t *testing.T) {
	m := newTestManager()
	m.MeshControlURL = "https://mesh.example.com"
	m.MeshAuthKey = "tskey-auth-test"
	m.MeshCACert = "-----BEGIN CERTIFICATE-----\ntest\n-----END CERTIFICATE-----"
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if hasContainer(pod, AgentContainerName) {
		t.Fatal("mesh agent must run in the workspace container")
	}
	workspace := containerByName(pod, ContainerName)
	if workspace == nil {
		t.Fatal("workspace container missing")
	}
	wantEnv := map[string]string{
		envWorkspaceName:  "app",
		envMeshControlURL: m.MeshControlURL,
		envMeshAuthKey:    m.MeshAuthKey,
		envMeshCACert:     m.MeshCACert,
		envMeshStateDir:   workspaceMeshStateDir,
	}
	for name, want := range wantEnv {
		if got := envValue(pod, ContainerName, name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	if got := envValue(pod, ContainerName, envAgentSidecar); got != "" {
		t.Fatalf("workspace agent sidecar marker = %q, want empty", got)
	}
	if workspace.StartupProbe == nil || workspace.StartupProbe.HTTPGet == nil || workspace.StartupProbe.HTTPGet.Path != "/readyz" {
		t.Fatalf("startup probe = %+v", workspace.StartupProbe)
	}
	if workspace.ReadinessProbe == nil || workspace.ReadinessProbe.HTTPGet == nil || workspace.ReadinessProbe.HTTPGet.Path != "/readyz" {
		t.Fatalf("readiness probe = %+v", workspace.ReadinessProbe)
	}
	mounted := false
	for _, mount := range workspace.VolumeMounts {
		if mount.Name == agentStateVolumeName && mount.MountPath == agentStateMountPath {
			mounted = true
		}
	}
	if !mounted {
		t.Fatalf("workspace agent state volume not mounted: %+v", workspace.VolumeMounts)
	}
}

func TestCreateInjectsMeshUnhealthyTimeout(t *testing.T) {
	for _, sidecar := range []bool{false, true} {
		m := newTestManager()
		m.MeshControlURL = "https://mesh.example.com"
		m.MeshAuthKey = "tskey-auth-test"
		m.MeshUnhealthyTimeout = 15 * time.Minute
		if sidecar {
			m.AgentImage = "ghcr.io/slimaineb/poddy:test"
		}
		ctx := context.Background()
		if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
			t.Fatal(err)
		}
		pod, err := m.Get(ctx, "app")
		if err != nil {
			t.Fatal(err)
		}
		container := ContainerName
		if sidecar {
			container = AgentContainerName
		}
		if got := envValue(pod, container, envMeshUnhealthyTimeout); got != "15m0s" {
			t.Fatalf("sidecar=%v mesh unhealthy timeout = %q, want 15m0s", sidecar, got)
		}
	}
}

func TestCreateFallsBackToInWorkspaceAgent(t *testing.T) {
	m := newTestManager()
	m.AgentURL = "http://poddy-agent.poddy.svc:8091"
	m.AgentToken = func(workspace, owner string) (string, error) {
		return "agent-token", nil
	}
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if got := envValue(pod, ContainerName, envAgentToken); got != "" {
		t.Fatalf("workspace agent token leaked into pod spec: %q", got)
	}
	secretName, key := envSecretRef(pod, ContainerName, envAgentToken)
	if secretName != AgentTokenSecretName("app") || key != agentTokenSecretKey {
		t.Fatalf("workspace agent token ref = %q/%q", secretName, key)
	}
	if hasContainer(pod, AgentContainerName) {
		t.Fatal("unexpected agent sidecar")
	}
	if got := envValue(pod, ContainerName, envAgentSidecar); got != "" {
		t.Fatalf("workspace agent sidecar marker = %q, want empty", got)
	}
	if got := envValue(pod, ContainerName, envAgentRefreshFile); got != agentTokenRefreshFile {
		t.Fatalf("agent refresh file = %q, want %q", got, agentTokenRefreshFile)
	}
	assertAgentTokenVolume(t, pod, "app")
}

func TestAgentSidecarUsesImageRegistryMirror(t *testing.T) {
	m := newTestManager()
	m.ImageRegistry = "mirror.example.com"
	m.AgentURL = "http://poddy-agent.poddy.svc:8091"
	m.AgentImage = "ghcr.io/slimaineb/poddy:test"
	m.AgentToken = func(workspace, owner string) (string, error) {
		return "agent-token", nil
	}
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	agent := containerByName(pod, AgentContainerName)
	if agent == nil {
		t.Fatal("agent sidecar missing")
	}
	if want := "mirror.example.com/slimaineb/poddy:test"; agent.Image != want {
		t.Fatalf("agent image = %q, want %q", agent.Image, want)
	}
}

func hasCapability(container *corev1.Container, want corev1.Capability) bool {
	if container == nil || container.SecurityContext == nil || container.SecurityContext.Capabilities == nil {
		return false
	}
	for _, capability := range container.SecurityContext.Capabilities.Add {
		if capability == want {
			return true
		}
	}
	return false
}

func TestCreateAppliesDefaultStorageClass(t *testing.T) {
	m := newTestManager()
	m.DefaultStorageClass = "gp3"
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}

	pvc, err := m.Client.CoreV1().PersistentVolumeClaims("poddy").Get(ctx, "poddy-app", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if pvc.Spec.StorageClassName == nil || *pvc.Spec.StorageClassName != "gp3" {
		t.Fatalf("storage class = %v", pvc.Spec.StorageClassName)
	}

	if _, err := m.Stop(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	state, err := m.State(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if state.StorageClass != "gp3" {
		t.Fatalf("state storage class = %q", state.StorageClass)
	}
}

func TestCreateAppliesDefaultStorageClassWithoutTemplateParameter(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"custom.template.yaml": `name: custom
displayName: Custom
image: example/workspace:latest
parameters:
  - name: storage
    default: 5Gi
`,
		"custom.pod.yaml": `apiVersion: v1
kind: Pod
spec:
  containers:
    - name: workspace
      image: example/workspace:latest
      volumeMounts:
        - name: home
          mountPath: /home/dev
  volumes:
    - name: home
      persistentVolumeClaim:
        claimName: "{{ .PVCName }}"
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := templates.Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	m := newTestManager()
	m.Templates = catalog
	m.DefaultTemplate = "custom"
	m.DefaultStorageClass = "gp3"
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	pvc, err := m.Client.CoreV1().PersistentVolumeClaims("poddy").Get(ctx, "poddy-app", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if pvc.Spec.StorageClassName == nil || *pvc.Spec.StorageClassName != "gp3" {
		t.Fatalf("storage class = %v", pvc.Spec.StorageClassName)
	}

	pod, err := m.Client.CoreV1().Pods("poddy").Get(ctx, PodName("app"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if hasCapability(containerByName(pod, ContainerName), "SYS_RESOURCE") {
		t.Fatal("custom template workspace container got SYS_RESOURCE")
	}
}

func TestCreateRewritesImageRegistry(t *testing.T) {
	m := newTestManager()
	m.ImageRegistry = "mirror.example.com"
	m.ImagePullSecrets = []string{"registry-pull"}
	ctx := context.Background()

	ws, err := m.Create(ctx, CreateRequest{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "mirror.example.com/slimaineb/poddy-workspace-base:latest"; ws.Image != want {
		t.Fatalf("workspace image = %q, want %q", ws.Image, want)
	}

	pod, err := m.Client.CoreV1().Pods("poddy").Get(ctx, PodName("app"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	images := map[string]string{}
	for _, container := range pod.Spec.Containers {
		images[container.Name] = container.Image
	}
	if want := "mirror.example.com/slimaineb/poddy-workspace-base:latest"; images[ContainerName] != want {
		t.Fatalf("workspace container image = %q, want %q", images[ContainerName], want)
	}
	if want := "mirror.example.com/gitpod/openvscode-server:latest"; images["code-server"] != want {
		t.Fatalf("code-server image = %q, want %q", images["code-server"], want)
	}
	if len(pod.Spec.ImagePullSecrets) != 1 || pod.Spec.ImagePullSecrets[0].Name != "registry-pull" {
		t.Fatalf("image pull secrets = %+v", pod.Spec.ImagePullSecrets)
	}
}

func TestCreateRewritesImageRegistryPathOnce(t *testing.T) {
	m := newTestManager()
	m.ImageRegistry = "mirror.example.com/cache"
	ctx := context.Background()

	ws, err := m.Create(ctx, CreateRequest{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "mirror.example.com/cache/slimaineb/poddy-workspace-base:latest"; ws.Image != want {
		t.Fatalf("workspace image = %q, want %q", ws.Image, want)
	}

	pod, err := m.Client.CoreV1().Pods("poddy").Get(ctx, PodName("app"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	images := map[string]string{}
	for _, container := range pod.Spec.Containers {
		images[container.Name] = container.Image
	}
	if want := "mirror.example.com/cache/slimaineb/poddy-workspace-base:latest"; images[ContainerName] != want {
		t.Fatalf("workspace container image = %q, want %q", images[ContainerName], want)
	}
	if want := "mirror.example.com/cache/gitpod/openvscode-server:latest"; images["code-server"] != want {
		t.Fatalf("code-server image = %q, want %q", images["code-server"], want)
	}
}

func TestCreateRewritesImageRegistryMap(t *testing.T) {
	m := newTestManager()
	m.ImageRegistryMap = map[string]string{
		"ghcr.io":   "mirror.example.com/ghcr",
		"docker.io": "mirror.example.com/docker",
	}
	ctx := context.Background()

	ws, err := m.Create(ctx, CreateRequest{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "mirror.example.com/ghcr/slimaineb/poddy-workspace-base:latest"; ws.Image != want {
		t.Fatalf("workspace image = %q, want %q", ws.Image, want)
	}

	pod, err := m.Client.CoreV1().Pods("poddy").Get(ctx, PodName("app"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	images := map[string]string{}
	for _, container := range pod.Spec.Containers {
		images[container.Name] = container.Image
	}
	if want := "mirror.example.com/ghcr/slimaineb/poddy-workspace-base:latest"; images[ContainerName] != want {
		t.Fatalf("workspace container image = %q, want %q", images[ContainerName], want)
	}
	if want := "mirror.example.com/docker/gitpod/openvscode-server:latest"; images["code-server"] != want {
		t.Fatalf("code-server image = %q, want %q", images["code-server"], want)
	}
}

func TestCreateWithTemplateParameters(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	ws, err := m.Create(ctx, CreateRequest{
		Name:       "gows",
		Template:   "go",
		Parameters: map[string]string{"cpu": "2", "storage": "20Gi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ws.Template != "go" {
		t.Fatalf("template = %q", ws.Template)
	}

	pod, err := m.Client.CoreV1().Pods("poddy").Get(ctx, PodName("gows"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	container := pod.Spec.Containers[0]
	if got := container.Resources.Requests.Cpu().String(); got != "2" {
		t.Fatalf("cpu = %q", got)
	}
	if got := container.Resources.Requests.Memory().String(); got != "2Gi" {
		t.Fatalf("memory = %q", got)
	}
	pvc, err := m.Client.CoreV1().PersistentVolumeClaims("poddy").Get(ctx, "poddy-gows", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := pvc.Spec.Resources.Requests.Storage().String(); got != "20Gi" {
		t.Fatalf("storage = %q", got)
	}
}

func TestCreateRejectsBadInput(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	cases := []CreateRequest{
		{Name: ""},
		{Name: "Bad_Name"},
		{Name: "app", CPU: "nope"},
		{Name: "app", Memory: "nope"},
		{Name: "app", Storage: "nope"},
		{Name: "app", Template: "missing"},
		{Name: "app", Parameters: map[string]string{"unknown": "x"}},
	}
	for _, req := range cases {
		if _, err := m.Create(ctx, req); err == nil {
			t.Errorf("expected error for %+v", req)
		}
	}
}

func TestCreateRejectsDuplicate(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err == nil {
		t.Fatal("expected duplicate error")
	}
}

func TestCreateRejectsDuplicateStopped(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Stop(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err == nil {
		t.Fatal("expected duplicate error for stopped workspace")
	}
	if _, err := m.Get(ctx, "app"); !apierrors.IsNotFound(err) {
		t.Fatalf("stopped workspace was recreated: %v", err)
	}
	if _, err := m.State(ctx, "app"); err != nil {
		t.Fatalf("stopped state was removed: %v", err)
	}
}

func TestDeleteWorkspace(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, "app"); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Client.CoreV1().Pods("poddy").Get(ctx, PodName("app"), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("pod still exists: %v", err)
	}
	if _, err := m.Client.CoreV1().PersistentVolumeClaims("poddy").Get(ctx, "poddy-app", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("pvc still exists: %v", err)
	}
}

func TestListWorkspaces(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ctx, CreateRequest{Name: "two"}); err != nil {
		t.Fatal(err)
	}

	list, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("len = %d", len(list))
	}
}

func TestCreateWorkspaceWithSSH(t *testing.T) {
	m := newTestManager()
	m.AuthorizedKeys = []string{"ssh-ed25519 AAAATEST1 poddy", "ssh-ed25519 AAAATEST2 poddy"}
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "ssh"}); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Client.CoreV1().Pods("poddy").Get(ctx, PodName("ssh"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	container := pod.Spec.Containers[0]
	var value string
	for _, env := range container.Env {
		if env.Name == "SSH_AUTHORIZED_KEY" {
			value = env.Value
		}
	}
	if value != "ssh-ed25519 AAAATEST1 poddy\nssh-ed25519 AAAATEST2 poddy" {
		t.Fatalf("env = %q", value)
	}
}

func TestOwnerAndListByOwner(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "alice-ws", Owner: "alice@example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ctx, CreateRequest{Name: "bob-ws", Owner: "bob@example.com"}); err != nil {
		t.Fatal(err)
	}

	pod, err := m.Get(ctx, "alice-ws")
	if err != nil {
		t.Fatal(err)
	}
	if got := Owner(pod); got != "alice@example.com" {
		t.Fatalf("owner = %q", got)
	}

	list, err := m.ListByOwner(ctx, "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "alice-ws" || list[0].Owner != "alice@example.com" {
		t.Fatalf("owned list = %+v", list)
	}

	all, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("all list = %+v", all)
	}
}

func TestStopStartRestartWorkspace(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "app", Owner: "alice@example.com"}); err != nil {
		t.Fatal(err)
	}

	stopped, err := m.Stop(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Phase != "Stopped" || stopped.Owner != "alice@example.com" || !stopped.Persistent {
		t.Fatalf("stopped workspace = %+v", stopped)
	}
	if _, err := m.Get(ctx, "app"); !apierrors.IsNotFound(err) {
		t.Fatalf("pod still exists: %v", err)
	}
	if _, err := m.Client.CoreV1().PersistentVolumeClaims("poddy").Get(ctx, "poddy-app", metav1.GetOptions{}); err != nil {
		t.Fatalf("pvc removed on stop: %v", err)
	}
	state, err := m.State(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if state.Owner != "alice@example.com" || state.Storage != "500Mi" {
		t.Fatalf("state = %+v", state)
	}

	list, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "app" || list[0].Phase != "Stopped" {
		t.Fatalf("list = %+v", list)
	}

	if _, err := m.Start(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if pod.Labels[labelWorkspace] != "app" || pod.Labels[labelTemplate] != "base" {
		t.Fatalf("labels = %+v", pod.Labels)
	}
	sts, err := m.GetStatefulSet(ctx, "app")
	if err != nil || statefulSetReplicas(sts) != 1 {
		t.Fatalf("workspace not running after start: sts=%+v err=%v", sts, err)
	}

	pod.Annotations["test.poddy.io/marker"] = "before"
	if _, err := m.Client.CoreV1().Pods("poddy").Update(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Restart(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	pod, err = m.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pod.Annotations["test.poddy.io/marker"]; ok {
		t.Fatalf("pod was not recreated: %+v", pod.Annotations)
	}

	if _, err := m.Stop(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.State(ctx, "app"); !apierrors.IsNotFound(err) {
		t.Fatalf("state still exists: %v", err)
	}
	if _, err := m.Client.CoreV1().PersistentVolumeClaims("poddy").Get(ctx, "poddy-app", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("pvc still exists: %v", err)
	}
	list, err = m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("list = %+v", list)
	}
}

func TestStopStartEphemeralWorkspace(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "tmp", Parameters: map[string]string{"storage": ""}}); err != nil {
		t.Fatal(err)
	}
	stopped, err := m.Stop(ctx, "tmp")
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Persistent {
		t.Fatalf("ephemeral workspace marked persistent: %+v", stopped)
	}
	if _, err := m.Start(ctx, "tmp"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Client.CoreV1().PersistentVolumeClaims("poddy").Get(ctx, "poddy-tmp", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("unexpected pvc: %v", err)
	}
}

func TestWorkspaceLifecycleErrors(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	if _, err := m.Start(ctx, "missing"); !apierrors.IsNotFound(err) {
		t.Fatalf("start missing = %v", err)
	}
	if _, err := m.Stop(ctx, "missing"); !apierrors.IsNotFound(err) {
		t.Fatalf("stop missing = %v", err)
	}
	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(ctx, "app"); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("start running = %v", err)
	}
	if _, err := m.Stop(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Stop(ctx, "app"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("stop stopped = %v", err)
	}
	if _, err := m.Restart(ctx, "app"); err != nil {
		t.Fatalf("restart stopped = %v", err)
	}
}

func testAuthorizedKey(t *testing.T, comment string) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + " " + comment
}

func TestCreateWorkspaceUsesOwnerSSHKeys(t *testing.T) {
	m := newTestManager()
	alice := testAuthorizedKey(t, "alice@example.com")
	bob := testAuthorizedKey(t, "bob@example.com")
	admin := testAuthorizedKey(t, "admin")
	keys, err := sshkeys.Parse([]string{alice, bob, admin}, false)
	if err != nil {
		t.Fatal(err)
	}
	m.SSHKeys = keys

	if _, err := m.Create(context.Background(), CreateRequest{Name: "alice-ws", Owner: "alice@example.com"}); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Client.CoreV1().Pods("poddy").Get(context.Background(), PodName("alice-ws"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var value string
	for _, env := range pod.Spec.Containers[0].Env {
		if env.Name == "SSH_AUTHORIZED_KEY" {
			value = env.Value
		}
	}
	if !strings.Contains(value, alice) || !strings.Contains(value, admin) {
		t.Fatalf("authorized keys = %q", value)
	}
	if strings.Contains(value, bob) {
		t.Fatalf("bob key injected into alice workspace: %q", value)
	}

	secret, err := m.Client.CoreV1().Secrets("poddy").Get(context.Background(), "poddy-alice-ws-ssh-keys", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	authorized := string(secret.Data["authorized_keys"])
	if !strings.Contains(authorized, alice) || !strings.Contains(authorized, admin) || strings.Contains(authorized, bob) {
		t.Fatalf("secret authorized_keys = %q", authorized)
	}
	mounted := false
	for _, mount := range pod.Spec.Containers[0].VolumeMounts {
		if mount.Name == sshKeysVolumeName && mount.MountPath == sshKeysMountPath {
			mounted = true
		}
	}
	if !mounted {
		t.Fatalf("SSH keys Secret is not mounted: %+v", pod.Spec.Containers[0].VolumeMounts)
	}
}

func TestSnapshotRunningAndStopped(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	tmpl, err := m.Templates.Get("base")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ctx, CreateRequest{
		Name:       "snap",
		Owner:      "alice@example.com",
		Parameters: map[string]string{"storage": "10Gi"},
	}); err != nil {
		t.Fatal(err)
	}

	running, err := m.Snapshot(ctx, "snap")
	if err != nil {
		t.Fatal(err)
	}
	if running.DesiredState != "running" || running.TemplateVersion != tmpl.Version || running.Parameters["storage"] != "10Gi" {
		t.Fatalf("running snapshot = %+v", running)
	}

	if _, err := m.Stop(ctx, "snap"); err != nil {
		t.Fatal(err)
	}
	stopped, err := m.Snapshot(ctx, "snap")
	if err != nil {
		t.Fatal(err)
	}
	if stopped.DesiredState != "stopped" || stopped.Phase != "Stopped" || stopped.StoppedAt.IsZero() {
		t.Fatalf("stopped snapshot = %+v", stopped)
	}
}

func TestSnapshotTerminatingStopped(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	if _, err := m.Create(ctx, CreateRequest{Name: "snap", Owner: "alice@example.com"}); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Get(ctx, "snap")
	if err != nil {
		t.Fatal(err)
	}
	state := m.stateForPod(ctx, pod)
	state.StoppedAt = time.Now().UTC()
	states, err := m.stateStore().Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	states["snap"] = state
	if err := m.stateStore().Save(ctx, states); err != nil {
		t.Fatal(err)
	}

	now := metav1.NewTime(time.Now().UTC())
	pod.DeletionTimestamp = &now
	if _, err := m.Client.CoreV1().Pods(m.Namespace).Update(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := m.Snapshot(ctx, "snap")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.DesiredState != "stopped" || snapshot.Phase != "Terminating" || snapshot.StoppedAt.IsZero() {
		t.Fatalf("terminating snapshot = %+v", snapshot)
	}
}

func TestPreviewUsage(t *testing.T) {
	m := newTestManager()
	usage, err := m.PreviewUsage(CreateRequest{
		Name:       "preview",
		Template:   "base",
		CPU:        "2",
		Memory:     "4Gi",
		Storage:    "10Gi",
		Parameters: map[string]string{"browserVSCode": "false"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if usage.CPU.Cmp(resource.MustParse("2")) != 0 {
		t.Fatalf("cpu = %s", usage.CPU.String())
	}
	if usage.Memory.Cmp(resource.MustParse("4Gi")) != 0 {
		t.Fatalf("memory = %s", usage.Memory.String())
	}
	if usage.Storage.Cmp(resource.MustParse("10Gi")) != 0 {
		t.Fatalf("storage = %s", usage.Storage.String())
	}
}

func TestPreviewUsageExcludesPlatformSidecars(t *testing.T) {
	m := newTestManager()
	m.AgentURL = "http://poddy-agent.poddy.svc:8091"
	m.AgentImage = "ghcr.io/slimaineb/poddy:test"
	m.AgentToken = func(workspace, owner string) (string, error) {
		return "agent-token", nil
	}
	usage, err := m.PreviewUsage(CreateRequest{
		Name: "preview",
	})
	if err != nil {
		t.Fatal(err)
	}
	if usage.CPU.Cmp(resource.MustParse("500m")) != 0 {
		t.Fatalf("cpu = %s", usage.CPU.String())
	}
	if usage.Memory.Cmp(resource.MustParse("1Gi")) != 0 {
		t.Fatalf("memory = %s", usage.Memory.String())
	}
}

func TestCreateQuotaCheckRunsBeforeResources(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()
	called := false

	_, err := m.Create(ctx, CreateRequest{
		Name: "blocked",
		QuotaCheck: func(usage ResourceUsage) error {
			called = true
			if usage.Storage.Cmp(resource.MustParse("500Mi")) != 0 {
				t.Fatalf("storage = %s", usage.Storage.String())
			}
			return errors.New("quota exceeded")
		},
	})
	if err == nil || !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatalf("create error = %v", err)
	}
	if !called {
		t.Fatal("quota check was not called")
	}
	if _, err := m.Client.CoreV1().PersistentVolumeClaims("poddy").Get(ctx, "poddy-blocked", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("pvc should not exist: %v", err)
	}
	if _, err := m.Client.CoreV1().Pods("poddy").Get(ctx, PodName("blocked"), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("pod should not exist: %v", err)
	}
}

func TestListIncludesWorkspaceUsage(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()
	if _, err := m.Create(ctx, CreateRequest{
		Name:       "usage",
		Template:   "base",
		CPU:        "2",
		Memory:     "1Gi",
		Storage:    "7Gi",
		Parameters: map[string]string{"browserVSCode": "false"},
	}); err != nil {
		t.Fatal(err)
	}

	list, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("list = %+v", list)
	}
	ws := list[0]
	if ws.CPU != "2" || ws.Memory != "1Gi" || ws.Storage != "7Gi" {
		t.Fatalf("usage = cpu %q memory %q storage %q", ws.CPU, ws.Memory, ws.Storage)
	}
}

func TestLegacyBarePodMigratesToStatefulSet(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "legacy",
			Namespace: "poddy",
			Labels: map[string]string{
				labelName:      AppName,
				labelWorkspace: "legacy",
			},
			Annotations: map[string]string{annotationOwner: "alice@example.com"},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: ContainerName, Image: "example/workspace:1"}},
		},
	}
	if _, err := m.Client.CoreV1().Pods("poddy").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Get(ctx, "legacy"); err != nil {
		t.Fatalf("legacy pod lookup: %v", err)
	}
	ws, err := m.GetWorkspace(ctx, "legacy")
	if err != nil {
		t.Fatalf("legacy workspace lookup: %v", err)
	}
	if ws.Owner != "alice@example.com" {
		t.Fatalf("owner = %q", ws.Owner)
	}

	stopped, err := m.Stop(ctx, "legacy")
	if err != nil {
		t.Fatalf("stop legacy: %v", err)
	}
	if stopped.Phase != "Stopped" {
		t.Fatalf("phase = %q", stopped.Phase)
	}
	if _, err := m.Get(ctx, "legacy"); !apierrors.IsNotFound(err) {
		t.Fatalf("legacy pod still present: %v", err)
	}
	sts, err := m.GetStatefulSet(ctx, "legacy")
	if err != nil {
		t.Fatalf("statefulset: %v", err)
	}
	if statefulSetReplicas(sts) != 0 {
		t.Fatalf("replicas = %d", statefulSetReplicas(sts))
	}

	if _, err := m.Start(ctx, "legacy"); err != nil {
		t.Fatalf("start migrated workspace: %v", err)
	}
	if _, err := m.Get(ctx, "legacy"); err != nil {
		t.Fatalf("pod after start: %v", err)
	}

	legacy2 := pod.DeepCopy()
	legacy2.Name = "legacy2"
	legacy2.Labels = copyStringMap(pod.Labels)
	legacy2.Labels[labelWorkspace] = "legacy2"
	if _, err := m.Client.CoreV1().Pods("poddy").Create(ctx, legacy2, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(ctx, "legacy2"); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("start running legacy = %v, want already running", err)
	}
	if _, err := m.Restart(ctx, "legacy2"); err != nil {
		t.Fatalf("restart legacy: %v", err)
	}
	if _, err := m.Get(ctx, "legacy2"); err != nil {
		t.Fatalf("pod after legacy restart: %v", err)
	}
	if _, err := m.Client.CoreV1().Pods("poddy").Get(ctx, "legacy2", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("legacy pod still present after restart: %v", err)
	}
}

func TestPrefixedLegacyBarePodLookup(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      StatefulSetName("legacy"),
			Namespace: "poddy",
			Labels: map[string]string{
				labelName:      AppName,
				labelWorkspace: "legacy",
			},
			Annotations: map[string]string{annotationOwner: "alice@example.com"},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: ContainerName, Image: "example/workspace:1"}},
		},
	}
	if _, err := m.Client.CoreV1().Pods("poddy").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get(ctx, "legacy"); err != nil {
		t.Fatalf("prefixed legacy pod lookup: %v", err)
	}
	ws, err := m.GetWorkspace(ctx, "legacy")
	if err != nil {
		t.Fatalf("prefixed legacy workspace lookup: %v", err)
	}
	if ws.Owner != "alice@example.com" {
		t.Fatalf("owner = %q", ws.Owner)
	}
}

func TestMigrateLegacyStoppedState(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()

	state := WorkspaceState{
		Name:     "old",
		Template: "base",
		Owner:    "alice@example.com",
		Storage:  "5Gi",
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: ContainerName, Image: "example/workspace:1"}},
		},
	}
	if err := m.stateStore().Save(ctx, map[string]WorkspaceState{"old": state}); err != nil {
		t.Fatal(err)
	}

	if err := m.MigrateLegacy(ctx); err != nil {
		t.Fatal(err)
	}
	sts, err := m.GetStatefulSet(ctx, "old")
	if err != nil {
		t.Fatal(err)
	}
	if statefulSetReplicas(sts) != 0 {
		t.Fatalf("replicas = %d", statefulSetReplicas(sts))
	}
	ws, err := m.GetWorkspace(ctx, "old")
	if err != nil {
		t.Fatal(err)
	}
	if ws.Phase != "Stopped" || ws.Owner != "alice@example.com" || ws.Template != "base" {
		t.Fatalf("workspace = %+v", ws)
	}
	if _, ok, err := m.stateStore().Get(ctx, "old"); err != nil || ok {
		t.Fatalf("legacy state after migration: ok=%v err=%v", ok, err)
	}

	if _, err := m.Start(ctx, "old"); err != nil {
		t.Fatalf("start migrated workspace: %v", err)
	}
	if _, err := m.Get(ctx, "old"); err != nil {
		t.Fatalf("pod after start: %v", err)
	}
}

func assertAgentTokenVolume(t *testing.T, pod *corev1.Pod, workspace string) {
	t.Helper()
	found := false
	for _, volume := range pod.Spec.Volumes {
		if volume.Name != agentTokenVolumeName {
			continue
		}
		found = true
		if volume.Secret == nil || volume.Secret.SecretName != AgentTokenSecretName(workspace) {
			t.Fatalf("agent token volume = %+v", volume)
		}
	}
	if !found {
		t.Fatal("agent token volume missing")
	}
	for _, container := range pod.Spec.Containers {
		for _, mount := range container.VolumeMounts {
			if mount.Name == agentTokenVolumeName {
				if mount.MountPath != agentTokenMountPath || !mount.ReadOnly {
					t.Fatalf("agent token mount = %+v", mount)
				}
				return
			}
		}
	}
	t.Fatal("agent token mount missing")
}

func TestRefreshAgentTokens(t *testing.T) {
	m := newTestManager()
	m.AgentURL = "http://poddy-agent.poddy.svc:8091"
	m.AgentTokenTTL = time.Hour
	calls := 0
	m.AgentToken = func(workspace, owner string) (string, error) {
		calls++
		if workspace != "app" || owner != "alice@example.com" {
			t.Fatalf("token request = %q/%q", workspace, owner)
		}
		return fmt.Sprintf("agent-token-%d", calls), nil
	}
	ctx := context.Background()
	if _, err := m.Create(ctx, CreateRequest{Name: "app", Owner: "alice@example.com"}); err != nil {
		t.Fatal(err)
	}
	pod, err := m.Client.CoreV1().Pods("poddy").Get(ctx, PodName("app"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod.Status.Phase = corev1.PodRunning
	if _, err := m.Client.CoreV1().Pods("poddy").UpdateStatus(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}

	secretName := AgentTokenSecretName("app")
	secret, err := m.Client.CoreV1().Secrets("poddy").Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	secret.Data[agentTokenSecretKey] = []byte("stale")
	if _, err := m.Client.CoreV1().Secrets("poddy").Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := m.RefreshAgentTokens(ctx); err != nil {
		t.Fatal(err)
	}
	secret, err = m.Client.CoreV1().Secrets("poddy").Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(secret.Data[agentTokenSecretKey]); got == "stale" || got == "" {
		t.Fatalf("agent token was not refreshed: %q", got)
	}
}

func TestAgentSidecarHasMeshHealthProbes(t *testing.T) {
	agent := agentSidecar("image", "", "app", "", "https://mesh.example.com", "tskey-auth-test", "", "")
	if len(agent.Ports) != 1 || agent.Ports[0].Name != "health" || agent.Ports[0].ContainerPort != 8081 {
		t.Fatalf("health port = %+v", agent.Ports)
	}
	if agent.StartupProbe == nil || agent.StartupProbe.HTTPGet == nil || agent.StartupProbe.HTTPGet.Path != "/readyz" {
		t.Fatalf("startup probe = %+v", agent.StartupProbe)
	}
	if agent.ReadinessProbe == nil || agent.ReadinessProbe.HTTPGet == nil || agent.ReadinessProbe.HTTPGet.Path != "/readyz" {
		t.Fatalf("readiness probe = %+v", agent.ReadinessProbe)
	}
	if agent.LivenessProbe == nil || agent.LivenessProbe.HTTPGet == nil || agent.LivenessProbe.HTTPGet.Path != "/healthz" {
		t.Fatalf("liveness probe = %+v", agent.LivenessProbe)
	}
}
