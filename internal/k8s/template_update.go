package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"poddy/internal/templates"
)

var templateManagedAnnotations = []string{
	annotationApps,
	annotationParameters,
	annotationSchedule,
	annotationIdleTimeout,
	annotationStorage,
	annotationStorageClass,
	annotationWorkspacePath,
	annotationWorkspaceUser,
	annotationPortalURL,
	annotationTemplateVersion,
}

type templateUpdate struct {
	target string
	pod    *corev1.Pod
}

// UpdateTemplate switches a workspace to another version of its template. The
// workspace keeps its volume, owner, apps, schedule, and portal URL. Running
// workspaces are recreated; stopped workspaces are updated in place.
func (m *Manager) UpdateTemplate(ctx context.Context, name, version string) (Workspace, error) {
	if err := validateName(name); err != nil {
		return Workspace{}, err
	}
	release, err := m.lockWorkspace(ctx, name)
	if err != nil {
		return Workspace{}, err
	}
	defer release()
	return m.updateTemplate(ctx, name, version)
}

func (m *Manager) updateTemplate(ctx context.Context, name, version string) (Workspace, error) {
	if m.Templates == nil {
		return Workspace{}, fmt.Errorf("template catalog is not configured")
	}
	sts, err := m.getStatefulSet(ctx, name)
	if apierrors.IsNotFound(err) {
		return Workspace{}, apierrors.NewNotFound(schema.GroupResource{Resource: "workspaces"}, name)
	}
	if err != nil {
		return Workspace{}, err
	}

	state := stateFromStatefulSet(sts)
	if state.Region == "" {
		state.Region = m.Region
	}
	update, err := m.prepareTemplateUpdate(ctx, name, state, version)
	if err != nil {
		return Workspace{}, err
	}
	if update == nil {
		return m.GetWorkspace(ctx, name)
	}

	running := statefulSetReplicas(sts) > 0
	updated, err := m.writeTemplateUpdate(ctx, name, update.pod)
	if err != nil {
		return Workspace{}, err
	}
	if !running {
		return workspaceWithPhase(workspaceFromStatefulSet(updated), "Stopped"), nil
	}
	if err := m.deleteWorkspacePod(ctx, name); err != nil {
		return Workspace{}, err
	}
	return m.GetWorkspace(ctx, name)
}

func (m *Manager) prepareTemplateUpdate(ctx context.Context, name string, state WorkspaceState, version string) (*templateUpdate, error) {
	templateName := state.Template
	if templateName == "" {
		return nil, fmt.Errorf("workspace %q has no template", name)
	}
	target, tmpl, err := m.resolveTemplateVersion(templateName, version)
	if err != nil {
		return nil, err
	}
	if state.TemplateVersion == target {
		return nil, nil
	}

	resolved, err := m.resolveTemplate(CreateRequest{
		Name:          name,
		Template:      templateName,
		Parameters:    mergeTemplateParameters(state, tmpl),
		Apps:          state.Apps,
		Owner:         state.Owner,
		OwnerUsername: state.OwnerUsername,
		OwnerEmail:    state.OwnerEmail,
		Region:        state.Region,
		Storage:       state.Storage,
		PortalURL:     state.PortalURL,
	}, templateName, tmpl)
	if err != nil {
		return nil, err
	}

	pod, err := m.buildUpdatedPod(ctx, name, state, target, tmpl, resolved)
	if err != nil {
		return nil, err
	}
	return &templateUpdate{target: target, pod: pod}, nil
}

func (m *Manager) resolveTemplateVersion(templateName, version string) (string, *templates.Template, error) {
	target := strings.TrimSpace(version)
	if target == "" {
		var err error
		target, err = m.Templates.ActiveVersion(templateName)
		if err != nil {
			return "", nil, err
		}
	}
	tmpl, err := m.Templates.GetVersion(templateName, target)
	if err != nil {
		return "", nil, err
	}
	if target == "" {
		target = tmpl.Version
	}
	return target, tmpl, nil
}

func mergeTemplateParameters(state WorkspaceState, tmpl *templates.Template) map[string]string {
	params := make(map[string]string, len(state.Parameters))
	for key, value := range state.Parameters {
		if templateHasParameter(tmpl, key) {
			params[key] = value
		}
	}
	if state.StorageClass != "" && templateHasParameter(tmpl, "storageClass") {
		params["storageClass"] = state.StorageClass
	}
	return params
}

func (m *Manager) buildUpdatedPod(ctx context.Context, name string, state WorkspaceState, target string, tmpl *templates.Template, resolved resolvedCreate) (*corev1.Pod, error) {
	pod := resolved.pod
	pod.Name = PodName(name)
	pod.Namespace = m.Namespace
	if pod.Labels == nil {
		pod.Labels = map[string]string{}
	}
	for key, value := range resolved.labels {
		pod.Labels[key] = value
	}
	for key, value := range labels(name) {
		pod.Labels[key] = value
	}
	pod.Labels[labelTemplate] = state.Template
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	if state.Owner != "" {
		pod.Annotations[annotationOwner] = state.Owner
	}
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	setAnnotation(pod.Annotations, annotationOwnerUsername, state.OwnerUsername)
	setAnnotation(pod.Annotations, annotationOwnerEmail, state.OwnerEmail)
	setAnnotation(pod.Annotations, annotationRegion, state.Region)
	if err := m.applyWorkspaceRuntime(ctx, pod, state.Owner, state.Template, name, state.PortalURL, resolved.workspaceUser, tmpl.ExternalAuth); err != nil {
		return nil, err
	}
	if pod.Spec.RestartPolicy == "" {
		pod.Spec.RestartPolicy = corev1.RestartPolicyAlways
	}
	if resolved.apps != nil {
		pod.Annotations[annotationApps] = strings.Join(resolved.apps, ",")
	}
	setAnnotation(pod.Annotations, annotationTemplateVersion, target)
	setAnnotation(pod.Annotations, annotationStorage, state.Storage)
	storageClass := resolved.params["storageClass"]
	if storageClass == "" {
		storageClass = state.StorageClass
	}
	setAnnotation(pod.Annotations, annotationStorageClass, storageClass)
	setAnnotation(pod.Annotations, annotationWorkspacePath, resolved.workspacePath)
	setAnnotation(pod.Annotations, annotationWorkspaceUser, resolved.workspaceUser)
	setAnnotation(pod.Annotations, annotationPortalURL, state.PortalURL)
	if len(resolved.params) > 0 {
		if raw, err := json.Marshal(resolved.params); err == nil {
			pod.Annotations[annotationParameters] = string(raw)
		}
	}
	if state.Schedule != nil {
		if raw, err := json.Marshal(state.Schedule); err == nil {
			pod.Annotations[annotationSchedule] = string(raw)
		}
	}
	setIdleTimeoutAnnotation(pod.Annotations, state.IdleTimeoutMinutes)
	return pod, nil
}

func (m *Manager) writeTemplateUpdate(ctx context.Context, name string, pod *corev1.Pod) (*appsv1.StatefulSet, error) {
	return m.mutateStatefulSet(ctx, name, func(sts *appsv1.StatefulSet) error {
		sts.Spec.Template = corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels:      pod.Labels,
				Annotations: copyStringMap(pod.Annotations),
			},
			Spec: pod.Spec,
		}
		if sts.Annotations == nil {
			sts.Annotations = map[string]string{}
		}
		for _, key := range templateManagedAnnotations {
			delete(sts.Annotations, key)
		}
		for key, value := range pod.Annotations {
			sts.Annotations[key] = value
		}
		return nil
	})
}

func (m *Manager) deleteWorkspacePod(ctx context.Context, name string) error {
	grace := int64(0)
	err := m.Client.CoreV1().Pods(m.Namespace).Delete(ctx, PodName(name), metav1.DeleteOptions{
		GracePeriodSeconds: &grace,
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
