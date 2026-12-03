package server

import (
	"context"
	"strings"

	"poddy/internal/sshca"
)

func (s *Server) workspaceUser(ctx context.Context, name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return sshca.WorkspacePrincipal
	}
	if s.Regions != nil {
		if _, info, err := s.Regions.FindWorkspace(ctx, name, s.hubAdminIdentity()); err == nil {
			if user := strings.TrimSpace(info.WorkspaceUser); user != "" {
				return user
			}
		}
	}
	if s.Workspaces != nil {
		if workspace, err := s.Workspaces.GetWorkspace(ctx, name); err == nil {
			if user := strings.TrimSpace(workspace.WorkspaceUser); user != "" {
				return user
			}
		}
	}
	return sshca.WorkspacePrincipal
}
