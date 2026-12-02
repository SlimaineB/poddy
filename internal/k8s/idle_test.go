package k8s

import (
	"context"
	"testing"
)

func TestSetIdleTimeoutRunningAndStopped(t *testing.T) {
	m := newTestManager()
	ctx := context.Background()
	if _, err := m.Create(ctx, CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}

	minutes := 30
	ws, err := m.SetIdleTimeout(ctx, "app", &minutes)
	if err != nil {
		t.Fatal(err)
	}
	if ws.IdleTimeoutMinutes == nil || *ws.IdleTimeoutMinutes != 30 {
		t.Fatalf("running idle timeout = %+v", ws.IdleTimeoutMinutes)
	}
	sts, err := m.GetStatefulSet(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if sts.Annotations[annotationIdleTimeout] != "30" || sts.Spec.Template.Annotations[annotationIdleTimeout] != "30" {
		t.Fatalf("annotations = %+v / %+v", sts.Annotations, sts.Spec.Template.Annotations)
	}

	if _, err := m.Stop(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	ws, err = m.GetWorkspace(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if ws.IdleTimeoutMinutes == nil || *ws.IdleTimeoutMinutes != 30 {
		t.Fatalf("stopped idle timeout = %+v", ws.IdleTimeoutMinutes)
	}

	if _, err := m.Start(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	ws, err = m.GetWorkspace(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if ws.IdleTimeoutMinutes == nil || *ws.IdleTimeoutMinutes != 30 {
		t.Fatalf("restarted idle timeout = %+v", ws.IdleTimeoutMinutes)
	}

	zero := 0
	ws, err = m.SetIdleTimeout(ctx, "app", &zero)
	if err != nil {
		t.Fatal(err)
	}
	if ws.IdleTimeoutMinutes == nil || *ws.IdleTimeoutMinutes != 0 {
		t.Fatalf("disabled idle timeout = %+v", ws.IdleTimeoutMinutes)
	}

	ws, err = m.SetIdleTimeout(ctx, "app", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ws.IdleTimeoutMinutes != nil {
		t.Fatalf("cleared idle timeout = %+v", ws.IdleTimeoutMinutes)
	}
}
