package k8s

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"

	"poddy/internal/templates"
)

// applyWorkspaceRuntime refreshes the dynamic parts of a workspace pod:
// environment secrets, SSH keys, external auth, the workspace agent, and
// dotfiles. It is used whenever a pod is rendered or restarted.
func (m *Manager) externalAuthFor(templateName, version string) []templates.ExternalAuth {
	if m.Templates == nil || templateName == "" {
		return nil
	}
	var tmpl *templates.Template
	var err error
	if version != "" {
		tmpl, err = m.Templates.GetVersion(templateName, version)
	}
	if tmpl == nil || err != nil {
		tmpl, err = m.Templates.Get(templateName)
	}
	if err != nil {
		return nil
	}
	return tmpl.ExternalAuth
}

func (m *Manager) applyWorkspaceRuntime(ctx context.Context, pod *corev1.Pod, owner, templateName, name, portalURL, workspaceUser string, requirements []templates.ExternalAuth) error {
	if err := m.applyEnvironment(ctx, pod, owner, templateName, name); err != nil {
		return err
	}
	if err := m.applySSHKeys(ctx, pod, name, owner, workspaceUser); err != nil {
		return fmt.Errorf("SSH keys: %w", err)
	}
	if portalURL == "" {
		portalURL = m.PortalURL
	}
	env, err := m.prepareExternalAuth(ctx, owner, name, portalURL, requirements)
	if err != nil {
		return err
	}
	applyExternalAuthEnv(pod, name, portalURL, requirements, env)
	if err := m.applyAgentEnv(ctx, pod, name, owner); err != nil {
		return fmt.Errorf("workspace agent: %w", err)
	}
	if err := m.applyDotfiles(ctx, pod, owner); err != nil {
		return err
	}
	return nil
}
