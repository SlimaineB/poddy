package k8s

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"

	"poddy/internal/templates"
)

func (m *Manager) applyAgentEnv(ctx context.Context, pod *corev1.Pod, workspace, owner string) error {
	removeLegacyAgentSidecar(pod)
	container := containerByName(pod, ContainerName)
	if container == nil {
		return nil
	}
	if m.AgentURL == "" || m.AgentToken == nil {
		removeAgentEnv(pod)
		removeAgentTokenSecretMount(pod)
		return m.deleteAgentTokenSecret(ctx, workspace)
	}

	removeEnv(container, envAgentURL)
	removeEnv(container, envAgentToken)
	removeEnv(container, envAgentTokenFile)
	removeEnv(container, envAgentRefreshFile)
	removeAgentTokenSecretMountFromContainer(container)

	setEnv(container, envWorkspaceName, workspace)
	token, err := m.AgentToken(workspace, owner)
	if err != nil {
		return err
	}
	secretName := AgentTokenSecretName(workspace)
	if err := m.ensureAgentTokenSecret(ctx, workspace, token); err != nil {
		return err
	}
	setEnv(container, envAgentURL, m.AgentURL)
	setEnvFromSecret(container, envAgentToken, secretName, agentTokenSecretKey)
	setEnv(container, envAgentTokenFile, agentTokenFile)
	setEnv(container, envAgentRefreshFile, agentTokenRefreshFile)
	mountAgentTokenSecret(pod, container, workspace)
	mountAgentTokenState(pod, container)
	return nil
}

const (
	legacyAgentContainerName = "poddy-agent"
	legacyAgentSidecarEnv    = "PODDY_AGENT_SIDECAR"

	agentStateVolumeName = "poddy-agent-state"
	agentStateMountPath  = "/var/lib/poddy"
	agentTokenFile       = agentStateMountPath + "/agent-token"

	workspaceVolumeName = "workspace"
)

// removeLegacyAgentSidecar migrates StatefulSets created before the sidecar
// option was removed. The in-workspace agent is the only supported layout.
func removeLegacyAgentSidecar(pod *corev1.Pod) {
	kept := pod.Spec.Containers[:0]
	for _, container := range pod.Spec.Containers {
		if container.Name == legacyAgentContainerName {
			continue
		}
		removeEnv(&container, legacyAgentSidecarEnv)
		kept = append(kept, container)
	}
	pod.Spec.Containers = kept
}

// mountAgentTokenState gives the agent a writable emptyDir so a token renewed
// after a container restart survives in the same pod. A new pod always gets a
// fresh token from the control plane.
func mountAgentTokenState(pod *corev1.Pod, container *corev1.Container) {
	if container == nil {
		return
	}
	found := false
	for i := range pod.Spec.Volumes {
		if pod.Spec.Volumes[i].Name == agentStateVolumeName {
			found = true
			break
		}
	}
	if !found {
		pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{
			Name: agentStateVolumeName,
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
		})
	}
	for _, mount := range container.VolumeMounts {
		if mount.Name == agentStateVolumeName {
			return
		}
	}
	container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{
		Name:      agentStateVolumeName,
		MountPath: agentStateMountPath,
	})
}

// mountAgentTokenSecret projects the token Secret into the pod so kubelet
// refreshes the file when the control plane rewrites the Secret.
func mountAgentTokenSecret(pod *corev1.Pod, container *corev1.Container, workspace string) {
	if container == nil {
		return
	}
	found := false
	for i := range pod.Spec.Volumes {
		if pod.Spec.Volumes[i].Name == agentTokenVolumeName {
			pod.Spec.Volumes[i].VolumeSource = corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{
					SecretName:  AgentTokenSecretName(workspace),
					DefaultMode: ptr.To[int32](0o444),
				},
			}
			found = true
			break
		}
	}
	if !found {
		pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{
			Name: agentTokenVolumeName,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{
					SecretName:  AgentTokenSecretName(workspace),
					DefaultMode: ptr.To[int32](0o444),
				},
			},
		})
	}
	for _, mount := range container.VolumeMounts {
		if mount.Name == agentTokenVolumeName {
			return
		}
	}
	container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{
		Name:      agentTokenVolumeName,
		ReadOnly:  true,
		MountPath: agentTokenMountPath,
	})
}

func removeAgentTokenSecretMount(pod *corev1.Pod) {
	kept := pod.Spec.Volumes[:0]
	for _, volume := range pod.Spec.Volumes {
		if volume.Name != agentTokenVolumeName {
			kept = append(kept, volume)
		}
	}
	pod.Spec.Volumes = kept
	for i := range pod.Spec.Containers {
		removeAgentTokenSecretMountFromContainer(&pod.Spec.Containers[i])
	}
}

func removeAgentTokenSecretMountFromContainer(container *corev1.Container) {
	kept := container.VolumeMounts[:0]
	for _, mount := range container.VolumeMounts {
		if mount.Name != agentTokenVolumeName {
			kept = append(kept, mount)
		}
	}
	container.VolumeMounts = kept
}

func removeAgentEnv(pod *corev1.Pod) {
	for i := range pod.Spec.Containers {
		removeEnv(&pod.Spec.Containers[i], envAgentURL)
		removeEnv(&pod.Spec.Containers[i], envAgentToken)
		removeEnv(&pod.Spec.Containers[i], envAgentTokenFile)
		removeEnv(&pod.Spec.Containers[i], envAgentRefreshFile)
	}
}

func (m *Manager) applyExternalAuth(ctx context.Context, pod *corev1.Pod, owner, workspace, portalURL string, requirements []templates.ExternalAuth) error {
	if m.ExternalAuth == nil || len(requirements) == 0 {
		return nil
	}
	if portalURL == "" {
		portalURL = m.PortalURL
	}
	env, err := m.ExternalAuth(ctx, owner, workspace, portalURL, requirements)
	if err != nil {
		return err
	}
	token := ""
	if m.ExternalAuthToken != nil {
		var tokenErr error
		token, tokenErr = m.ExternalAuthToken(workspace, owner)
		if tokenErr != nil {
			return tokenErr
		}
	}
	applyExternalAuthEnv(pod, owner, workspace, portalURL, requirements, env, token)
	return nil
}

func applyExternalAuthEnv(pod *corev1.Pod, owner, workspace, portalURL string, requirements []templates.ExternalAuth, env map[string]string, token string) {
	if len(env) == 0 && token == "" {
		return
	}
	targets := externalAuthContainers(pod)
	if len(targets) == 0 {
		return
	}
	baseEnv := make(map[string]string, len(env)+4)
	for name, value := range env {
		baseEnv[name] = value
	}
	ids := make([]string, 0, len(requirements))
	for _, requirement := range requirements {
		ids = append(ids, requirement.ID)
	}
	if portalURL == "" {
		portalURL = baseEnv[envPortalURL]
	}
	if portalURL != "" {
		baseEnv[envPortalURL] = portalURL
	}
	if workspace != "" {
		baseEnv[envWorkspaceName] = workspace
	}
	if len(ids) > 0 {
		baseEnv[envExternalAuthIDs] = strings.Join(ids, ",")
	}
	if len(baseEnv) > 0 {
		baseEnv[envGitAskpass] = ""
		baseEnv[envGitPrompt] = "0"
	}
	if token != "" {
		baseEnv[envWorkspaceToken] = token
	}
	workspacePath := strings.TrimRight(workspacePathFromPod(pod), "/")
	if workspacePath == "" {
		workspacePath = WorkspacePath
	}
	for _, container := range targets {
		containerEnv := make(map[string]string, len(baseEnv))
		for name, value := range baseEnv {
			containerEnv[name] = value
		}
		if len(baseEnv) > 0 {
			if container.Name == ContainerName {
				containerEnv[envGitAskpass] = "/usr/local/bin/poddy-git-askpass"
			} else {
				containerEnv[envGitAskpass] = workspacePath + "/.local/bin/poddy-git-askpass"
			}
		}
		for name, value := range containerEnv {
			setEnv(container, name, value)
		}
	}
	names := make([]string, 0, len(baseEnv))
	for name := range baseEnv {
		names = append(names, name)
	}
	sort.Strings(names)
	raw, err := json.Marshal(names)
	if err != nil {
		return
	}
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	pod.Annotations[annotationExternalAuthEnv] = string(raw)
}

func externalAuthContainers(pod *corev1.Pod) []*corev1.Container {
	if pod == nil {
		return nil
	}
	targets := make([]*corev1.Container, 0, 3)
	for i := range pod.Spec.Containers {
		switch pod.Spec.Containers[i].Name {
		case ContainerName, BrowserVSCodeContainer, JupyterLabContainer:
			targets = append(targets, &pod.Spec.Containers[i])
		}
	}
	return targets
}

func externalAuthEnvNames(pod *corev1.Pod) []string {
	if pod == nil || pod.Annotations == nil {
		return nil
	}
	var names []string
	if raw := pod.Annotations[annotationExternalAuthEnv]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &names)
	}
	return names
}

func stripExternalAuthEnv(spec *corev1.PodSpec, names []string) {
	remove := map[string]bool{
		envPortalURL:        true,
		envWorkspaceName:    true,
		envWorkspaceToken:   true,
		envExternalAuthIDs:  true,
		envGitAskpass:       true,
		envGitPrompt:        true,
		envAgentURL:         true,
		envAgentToken:       true,
		envAgentTokenFile:   true,
		envAgentRefreshFile: true,
	}
	for _, name := range names {
		remove[name] = true
	}
	for i := range spec.Containers {
		kept := spec.Containers[i].Env[:0]
		for _, item := range spec.Containers[i].Env {
			if !remove[item.Name] {
				kept = append(kept, item)
			}
		}
		spec.Containers[i].Env = kept
	}
}

func containerByName(pod *corev1.Pod, name string) *corev1.Container {
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == name {
			return &pod.Spec.Containers[i]
		}
	}
	return nil
}

func envValue(pod *corev1.Pod, containerName, name string) string {
	container := containerByName(pod, containerName)
	if container == nil {
		return ""
	}
	for _, item := range container.Env {
		if item.Name == name {
			return item.Value
		}
	}
	return ""
}

func setEnv(container *corev1.Container, name, value string) {
	for i := range container.Env {
		if container.Env[i].Name == name {
			container.Env[i].Value = value
			container.Env[i].ValueFrom = nil
			return
		}
	}
	container.Env = append(container.Env, corev1.EnvVar{Name: name, Value: value})
}

func setEnvFromSecret(container *corev1.Container, name, secretName, key string) {
	valueFrom := &corev1.EnvVarSource{
		SecretKeyRef: &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
			Key:                  key,
		},
	}
	for i := range container.Env {
		if container.Env[i].Name == name {
			container.Env[i].Value = ""
			container.Env[i].ValueFrom = valueFrom
			return
		}
	}
	container.Env = append(container.Env, corev1.EnvVar{Name: name, ValueFrom: valueFrom})
}

func secretEnv(name, secretName, key string) corev1.EnvVar {
	return corev1.EnvVar{
		Name: name,
		ValueFrom: &corev1.EnvVarSource{
			SecretKeyRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
				Key:                  key,
			},
		},
	}
}

func removeEnv(container *corev1.Container, name string) {
	kept := container.Env[:0]
	for _, item := range container.Env {
		if item.Name != name {
			kept = append(kept, item)
		}
	}
	container.Env = kept
}
