package k8s

import (
	"context"
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var immutableWorkspaceParameters = map[string]bool{
	"storage":       true,
	"storageClass":  true,
	"browserVSCode": true,
	"jupyterLab":    true,
}

// UpdateParameters re-renders a workspace with new values for its existing
// template parameters. Storage, storage class, and app sidecars are managed by
// dedicated workspace settings and cannot be changed here.
func (m *Manager) UpdateParameters(ctx context.Context, name string, overrides map[string]string, quotaCheck func(ResourceUsage) error) (Workspace, error) {
	if err := validateName(name); err != nil {
		return Workspace{}, err
	}
	release, err := m.lockWorkspace(ctx, name)
	if err != nil {
		return Workspace{}, err
	}
	defer release()
	return m.updateParameters(ctx, name, overrides, quotaCheck)
}

func (m *Manager) updateParameters(ctx context.Context, name string, overrides map[string]string, quotaCheck func(ResourceUsage) error) (Workspace, error) {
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
	if state.Template == "" {
		return Workspace{}, fmt.Errorf("workspace %q has no template", name)
	}
	target, tmpl, err := m.resolveTemplateVersion(state.Template, state.TemplateVersion)
	if err != nil {
		return Workspace{}, err
	}

	params := mergeTemplateParameters(state, tmpl)
	changed := false
	for key, value := range overrides {
		key = strings.TrimSpace(key)
		if !templateHasParameter(tmpl, key) {
			return Workspace{}, fmt.Errorf("unknown parameter %q", key)
		}
		if immutableWorkspaceParameters[key] {
			return Workspace{}, fmt.Errorf("parameter %q cannot be changed after creation", key)
		}
		value = strings.TrimSpace(value)
		if strings.TrimSpace(params[key]) != value {
			changed = true
		}
		params[key] = value
	}
	if !changed {
		return m.GetWorkspace(ctx, name)
	}

	resolved, err := m.resolveTemplate(CreateRequest{
		Name:       name,
		Template:   state.Template,
		Parameters: params,
		Apps:       state.Apps,
		Owner:      state.Owner,
		Storage:    state.Storage,
		PortalURL:  state.PortalURL,
	}, state.Template, tmpl)
	if err != nil {
		return Workspace{}, err
	}
	usage, err := resourceUsage(resolved.pod.Spec, state.Storage)
	if err != nil {
		return Workspace{}, err
	}
	if quotaCheck != nil {
		if err := quotaCheck(usage); err != nil {
			return Workspace{}, err
		}
	}

	pod, err := m.buildUpdatedPod(ctx, name, state, target, tmpl, resolved)
	if err != nil {
		return Workspace{}, err
	}
	running := statefulSetReplicas(sts) > 0
	updated, err := m.writeTemplateUpdate(ctx, name, pod)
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
