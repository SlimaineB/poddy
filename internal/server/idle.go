package server

import (
	"context"
	"errors"
	"log"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"poddy/internal/k8s"
	"poddy/internal/metadata"
)

const (
	// DefaultIdleInterval is how often workspace inactivity is evaluated.
	DefaultIdleInterval = time.Minute
	// idleCPUThreshold is the per-workspace CPU usage above which a workspace
	// is considered busy even without an interactive session. This keeps
	// background jobs from being stopped by the idle timeout.
	idleCPUThreshold = 0.05
)

// RunIdleLoop stops idle workspaces until the context is cancelled.
func (s *Server) RunIdleLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultIdleInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if err := s.ReconcileIdle(ctx, now); err != nil {
				log.Printf("workspace idle: %v", err)
			}
		}
	}
}

// ReconcileIdle stops running workspaces whose inactivity timeout has elapsed.
// A workspace with an enabled schedule is left to the scheduler.
func (s *Server) ReconcileIdle(ctx context.Context, now time.Time) error {
	if s.Workspaces == nil {
		return nil
	}
	workspaces, err := s.Workspaces.List(ctx)
	if err != nil {
		return err
	}
	var state k8s.AccessState
	if s.Access != nil {
		state, err = s.Access.Load(ctx)
		if err != nil {
			return err
		}
	}
	for _, workspace := range workspaces {
		if workspace.Phase != "Running" {
			continue
		}
		if workspace.Schedule != nil && workspace.Schedule.Enabled {
			continue
		}
		timeout := s.idleTimeoutFor(workspace)
		if timeout <= 0 {
			continue
		}
		last := lastWorkspaceActivity(workspace, state)
		if last.IsZero() || now.Sub(last) < timeout {
			continue
		}
		if s.workspaceUsingCPU(ctx, workspace.Name) {
			continue
		}
		stopped, err := s.Workspaces.Stop(ctx, workspace.Name)
		if apierrors.IsNotFound(err) || errors.Is(err, k8s.ErrNotRunning) {
			continue
		}
		if err != nil {
			log.Printf("workspace idle stop %s: %v", workspace.Name, err)
			continue
		}
		if s.Forwards != nil {
			s.Forwards.Remove(workspace.Name)
		}
		if s.Local != nil {
			_ = s.Local.RemoveSSHConfig(workspace.Name)
		}
		s.syncWorkspace(ctx, workspace.Name)
		s.recordIdleStop(ctx, stopped, timeout, now, last)
	}
	return nil
}

func (s *Server) idleTimeoutFor(workspace k8s.Workspace) time.Duration {
	if workspace.IdleTimeoutMinutes != nil {
		return time.Duration(*workspace.IdleTimeoutMinutes) * time.Minute
	}
	return s.DefaultIdleTimeout
}

func lastWorkspaceActivity(workspace k8s.Workspace, state k8s.AccessState) time.Time {
	var last time.Time
	if workspace.StartedAt != nil {
		last = *workspace.StartedAt
	}
	for _, presence := range state.Presence[workspace.Name] {
		if presence.LastSeen.After(last) {
			last = presence.LastSeen
		}
	}
	return last
}

func (s *Server) workspaceUsingCPU(ctx context.Context, name string) bool {
	if s.LiveMetrics == nil {
		return false
	}
	pod, err := s.Workspaces.Get(ctx, name)
	if err != nil {
		return false
	}
	metrics := s.LiveMetrics.Workspace(ctx, pod)
	for _, container := range metrics.Containers {
		if container.Name != k8s.ContainerName || container.Usage == nil || container.Usage.CPU == nil {
			continue
		}
		return *container.Usage.CPU >= idleCPUThreshold
	}
	if metrics.Usage.CPU == nil {
		return false
	}
	return *metrics.Usage.CPU >= idleCPUThreshold
}

func (s *Server) recordIdleStop(ctx context.Context, workspace k8s.Workspace, timeout time.Duration, now, last time.Time) {
	if s.Metadata == nil {
		return
	}
	auditCtx, cancel := context.WithTimeout(context.Background(), metadataTimeout)
	defer cancel()
	details := map[string]any{
		"idleMinutes":  int(timeout / time.Minute),
		"lastActivity": last,
	}
	if err := s.Metadata.RecordAudit(auditCtx, metadata.Event{
		Action:     "workspace.idle.stop",
		Outcome:    "success",
		Actor:      "system",
		ActorType:  "system",
		Namespace:  s.Workspaces.Namespace,
		TargetType: "workspace",
		TargetName: workspace.Name,
		Workspace:  workspace.Name,
		OccurredAt: now.UTC(),
		Details:    details,
	}); err != nil {
		log.Printf("audit: workspace.idle.stop: %v", err)
	}
}
