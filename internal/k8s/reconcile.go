package k8s

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
)

// legacyWorkspaceTokenEnv is the pre-agent-token workspace credential. It is
// stripped from older StatefulSet templates during reconcile.
const legacyWorkspaceTokenEnv = "PODDY_WORKSPACE_TOKEN" // #nosec G101 -- Environment variable name, not a credential.

// ReconcileAgents updates existing workspace StatefulSets with the current
// agent environment and probes. The StatefulSet update strategy is OnDelete, so
// running pods keep their old spec until they are recreated; new and restarted
// pods get the reconciled template.
func (m *Manager) ReconcileAgents(ctx context.Context) error {
	list, err := m.Client.AppsV1().StatefulSets(m.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list workspace statefulsets: %w", err)
	}
	var errs []error
	for i := range list.Items {
		name := workspaceName(&list.Items[i])
		if name == "" {
			continue
		}
		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			sts, err := m.getStatefulSet(ctx, name)
			if err != nil {
				return err
			}
			state := stateFromStatefulSet(sts)
			pod := podFromStatefulSet(sts)
			// Drop the legacy static workspace token from templates created
			// before the CLI switched to short-lived agent tokens.
			for i := range pod.Spec.Containers {
				removeEnv(&pod.Spec.Containers[i], legacyWorkspaceTokenEnv)
			}
			if err := m.applyAgentEnv(ctx, pod, name, state.Owner); err != nil {
				return err
			}
			portalURL := state.PortalURL
			if portalURL == "" {
				portalURL = m.PortalURL
			}
			if portalURL != "" {
				for _, container := range externalAuthContainers(pod) {
					setEnv(container, envPortalURL, portalURL)
					setEnv(container, envWorkspaceName, name)
				}
			}
			if equality.Semantic.DeepEqual(sts.Spec.Template.Spec, pod.Spec) {
				return nil
			}
			sts.Spec.Template.Spec = pod.Spec
			_, err = m.Client.AppsV1().StatefulSets(m.Namespace).Update(ctx, sts, metav1.UpdateOptions{})
			return err
		})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("reconcile workspace %s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}
