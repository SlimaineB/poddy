package k8s

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func idleTimeoutFromAnnotations(annotations map[string]string) *int {
	raw := strings.TrimSpace(annotations[annotationIdleTimeout])
	if raw == "" {
		return nil
	}
	minutes, err := strconv.Atoi(raw)
	if err != nil || minutes < 0 {
		return nil
	}
	return &minutes
}

func setIdleTimeoutAnnotation(annotations map[string]string, minutes *int) {
	if minutes == nil {
		delete(annotations, annotationIdleTimeout)
		return
	}
	annotations[annotationIdleTimeout] = strconv.Itoa(*minutes)
}

func workspaceStartedAt(pod *corev1.Pod) *time.Time {
	if pod == nil {
		return nil
	}
	if pod.Status.StartTime != nil && !pod.Status.StartTime.IsZero() {
		started := pod.Status.StartTime.Time
		return &started
	}
	if !pod.CreationTimestamp.IsZero() {
		started := pod.CreationTimestamp.Time
		return &started
	}
	return nil
}

// SetIdleTimeout updates the optional inactivity timeout of a running or
// stopped workspace. A nil value clears the workspace override; zero disables
// the idle stop explicitly.
func (m *Manager) SetIdleTimeout(ctx context.Context, name string, minutes *int) (Workspace, error) {
	if err := validateName(name); err != nil {
		return Workspace{}, err
	}
	if minutes != nil && *minutes < 0 {
		return Workspace{}, fmt.Errorf("idle timeout must be zero or positive")
	}
	release, err := m.lockWorkspace(ctx, name)
	if err != nil {
		return Workspace{}, err
	}
	defer release()

	if _, err := m.getStatefulSet(ctx, name); err == nil {
		updated, err := m.mutateStatefulSet(ctx, name, func(sts *appsv1.StatefulSet) error {
			if sts.Annotations == nil {
				sts.Annotations = map[string]string{}
			}
			if sts.Spec.Template.Annotations == nil {
				sts.Spec.Template.Annotations = map[string]string{}
			}
			setIdleTimeoutAnnotation(sts.Annotations, minutes)
			setIdleTimeoutAnnotation(sts.Spec.Template.Annotations, minutes)
			return nil
		})
		if err != nil {
			return Workspace{}, err
		}
		workspace := workspaceFromStatefulSet(updated)
		workspace.IdleTimeoutMinutes = cloneInt(minutes)
		return workspace, nil
	} else if !apierrors.IsNotFound(err) {
		return Workspace{}, err
	}

	pod, err := m.Get(ctx, name)
	if err == nil {
		state := m.stateForPod(ctx, pod)
		state.IdleTimeoutMinutes = cloneInt(minutes)
		if state.Annotations == nil {
			state.Annotations = map[string]string{}
		}
		setIdleTimeoutAnnotation(state.Annotations, minutes)
		raw, err := marshalState(state)
		if err != nil {
			return Workspace{}, err
		}
		if pod.Annotations == nil {
			pod.Annotations = map[string]string{}
		}
		pod.Annotations[annotationState] = raw
		setIdleTimeoutAnnotation(pod.Annotations, minutes)
		updated, err := m.Client.CoreV1().Pods(m.Namespace).Update(ctx, pod, metav1.UpdateOptions{})
		if err != nil {
			return Workspace{}, err
		}
		workspace := toWorkspace(updated)
		workspace.IdleTimeoutMinutes = cloneInt(minutes)
		return workspace, nil
	}
	if !apierrors.IsNotFound(err) {
		return Workspace{}, err
	}

	var out WorkspaceState
	err = m.stateStore().Update(ctx, func(states map[string]WorkspaceState) error {
		state, ok := states[name]
		if !ok {
			return apierrors.NewNotFound(schema.GroupResource{Resource: "workspaces"}, name)
		}
		if state.Name == "" {
			state.Name = name
		}
		state.IdleTimeoutMinutes = cloneInt(minutes)
		if state.Annotations == nil {
			state.Annotations = map[string]string{}
		}
		setIdleTimeoutAnnotation(state.Annotations, minutes)
		states[name] = state
		out = state
		return nil
	})
	if err != nil {
		return Workspace{}, err
	}
	return workspaceFromState(out, "Stopped"), nil
}

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
