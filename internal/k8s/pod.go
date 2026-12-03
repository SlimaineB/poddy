package k8s

import (
	"encoding/json"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"poddy/internal/templates"
)

func hasContainer(pod *corev1.Pod, name string) bool {
	return hasContainerSpec(pod.Spec, name)
}

func hasContainerSpec(spec corev1.PodSpec, name string) bool {
	for _, container := range spec.Containers {
		if container.Name == name {
			return true
		}
	}
	return false
}

func toWorkspace(pod *corev1.Pod) Workspace {
	phase := string(pod.Status.Phase)
	if pod.DeletionTimestamp != nil {
		phase = "Terminating"
	}
	cpu, memory := resourceRequests(pod.Spec)
	gpu := gpuRequests(pod.Spec)
	return Workspace{
		Name:               pod.Labels[labelWorkspace],
		Template:           pod.Labels[labelTemplate],
		TemplateVersion:    pod.Annotations[annotationTemplateVersion],
		Phase:              phase,
		Image:              containerImage(pod, ContainerName),
		Owner:              Owner(pod),
		Persistent:         hasPVC(pod),
		BrowserVSCode:      hasContainer(pod, BrowserVSCodeContainer),
		JupyterLab:         hasContainer(pod, JupyterLabContainer),
		Apps:               appsFromAnnotations(pod.Annotations),
		Parameters:         parametersFromAnnotations(pod.Annotations),
		CPU:                quantityString(cpu),
		Memory:             quantityString(memory),
		GPU:                quantityString(gpu),
		Storage:            storageFromPod(pod),
		WorkspacePath:      workspacePathFromPod(pod),
		WorkspaceUser:      workspaceUserFromPod(pod),
		Labels:             copyStringMap(pod.Labels),
		CreatedAt:          pod.CreationTimestamp.Time,
		StartedAt:          workspaceStartedAt(pod),
		IdleTimeoutMinutes: idleTimeoutFromAnnotations(pod.Annotations),
		Schedule:           scheduleFromPod(pod),
	}
}

func scheduleFromPod(pod *corev1.Pod) *Schedule {
	if pod != nil {
		if schedule := scheduleFromAnnotations(pod.Annotations); schedule != nil {
			return schedule
		}
	}
	state, ok := stateFromPodAnnotation(pod)
	if !ok {
		return nil
	}
	return state.Schedule
}

func workspaceFromState(state WorkspaceState, phase string) Workspace {
	cpu, memory := resourceRequests(state.Spec)
	gpu := gpuRequests(state.Spec)
	apps := state.Apps
	if apps == nil {
		apps = appsFromAnnotations(state.Annotations)
	}
	idleTimeout := state.IdleTimeoutMinutes
	if idleTimeout == nil {
		idleTimeout = idleTimeoutFromAnnotations(state.Annotations)
	}
	return Workspace{
		Name:               state.Name,
		Template:           state.Template,
		TemplateVersion:    state.TemplateVersion,
		Phase:              phase,
		Image:              state.Image,
		Owner:              state.Owner,
		Persistent:         state.Persistent,
		BrowserVSCode:      hasContainerSpec(state.Spec, BrowserVSCodeContainer),
		JupyterLab:         hasContainerSpec(state.Spec, JupyterLabContainer),
		Apps:               apps,
		Parameters:         copyStringMap(state.Parameters),
		CPU:                quantityString(cpu),
		Memory:             quantityString(memory),
		GPU:                quantityString(gpu),
		Storage:            state.Storage,
		WorkspacePath:      workspacePathFromState(state),
		WorkspaceUser:      workspaceUserFromState(state),
		Labels:             copyStringMap(state.Labels),
		CreatedAt:          state.CreatedAt,
		IdleTimeoutMinutes: cloneInt(idleTimeout),
		Schedule:           cloneSchedule(state.Schedule),
		StoppedBySchedule:  state.StoppedBySchedule,
	}
}

func resourceRequests(spec corev1.PodSpec) (cpu, memory resource.Quantity) {
	// Quotas and workspace summaries describe the user-controlled workspace
	// container. Platform sidecars (browser IDE, JupyterLab) are fixed
	// overhead and must not make a 1 CPU workspace fail a 1 CPU quota.
	hasWorkspace := hasContainerSpec(spec, ContainerName)
	for _, container := range spec.Containers {
		if hasWorkspace && container.Name != ContainerName {
			continue
		}
		if quantity, ok := container.Resources.Requests[corev1.ResourceCPU]; ok {
			cpu.Add(quantity)
		}
		if quantity, ok := container.Resources.Requests[corev1.ResourceMemory]; ok {
			memory.Add(quantity)
		}
	}
	return cpu, memory
}

func gpuRequests(spec corev1.PodSpec) resource.Quantity {
	var total resource.Quantity
	hasWorkspace := hasContainerSpec(spec, ContainerName)
	for _, container := range spec.Containers {
		if hasWorkspace && container.Name != ContainerName {
			continue
		}
		for name, quantity := range container.Resources.Requests {
			if isGPUResource(name) {
				total.Add(quantity)
			}
		}
		for name, quantity := range container.Resources.Limits {
			if !isGPUResource(name) {
				continue
			}
			if _, ok := container.Resources.Requests[name]; !ok {
				total.Add(quantity)
			}
		}
	}
	return total
}

func isGPUResource(name corev1.ResourceName) bool {
	return strings.Contains(strings.ToLower(string(name)), "gpu")
}

func quantityString(quantity resource.Quantity) string {
	if quantity.IsZero() {
		return ""
	}
	return quantity.String()
}

func workspacePathFromPod(pod *corev1.Pod) string {
	if pod != nil {
		if value := strings.TrimSpace(pod.Annotations[annotationWorkspacePath]); value != "" {
			return value
		}
		if container := containerByName(pod, ContainerName); container != nil {
			if value := strings.TrimSpace(container.WorkingDir); value != "" {
				return value
			}
		}
	}
	return WorkspacePath
}

func workspaceUserFromPod(pod *corev1.Pod) string {
	if pod != nil {
		if value := strings.TrimSpace(pod.Annotations[annotationWorkspaceUser]); value != "" {
			return value
		}
		if container := containerByName(pod, ContainerName); container != nil {
			for _, env := range container.Env {
				if env.Name == "PODDY_WORKSPACE_USER" && strings.TrimSpace(env.Value) != "" {
					return strings.TrimSpace(env.Value)
				}
			}
		}
	}
	return templates.DefaultWorkspaceUser
}

func workspaceUserFromState(state WorkspaceState) string {
	if value := strings.TrimSpace(state.WorkspaceUser); value != "" {
		return value
	}
	for _, container := range state.Spec.Containers {
		if container.Name != ContainerName {
			continue
		}
		for _, env := range container.Env {
			if env.Name == "PODDY_WORKSPACE_USER" && strings.TrimSpace(env.Value) != "" {
				return strings.TrimSpace(env.Value)
			}
		}
	}
	return templates.DefaultWorkspaceUser
}

func workspacePathFromState(state WorkspaceState) string {
	if value := strings.TrimSpace(state.WorkspacePath); value != "" {
		return value
	}
	for _, container := range state.Spec.Containers {
		if container.Name != ContainerName {
			continue
		}
		if value := strings.TrimSpace(container.WorkingDir); value != "" {
			return value
		}
	}
	return WorkspacePath
}

func storageFromPod(pod *corev1.Pod) string {
	if pod != nil && pod.Annotations[annotationStorage] != "" {
		return pod.Annotations[annotationStorage]
	}
	raw := pod.Annotations[annotationState]
	if raw == "" {
		return ""
	}
	var state WorkspaceState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return ""
	}
	return state.Storage
}

func containerImage(pod *corev1.Pod, name string) string {
	for _, container := range pod.Spec.Containers {
		if container.Name == name {
			return container.Image
		}
	}
	return ""
}

func hasPVC(pod *corev1.Pod) bool {
	for _, volume := range pod.Spec.Volumes {
		if volume.PersistentVolumeClaim != nil {
			return true
		}
	}
	return false
}
