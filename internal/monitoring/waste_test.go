package monitoring

import (
	"context"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

func TestWasteConfigMapStoreDefaultsAndRoundTrip(t *testing.T) {
	client := fake.NewClientset()
	store := NewWasteConfigMapStore(client, "poddy", "poddy-monitoring")

	got, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != DefaultWasteThresholds() {
		t.Fatalf("defaults = %+v, want %+v", got, DefaultWasteThresholds())
	}

	want := WasteThresholds{
		IdleCPUPercent:        35,
		IdleMemoryPercent:     40,
		ContendedPercent:      125,
		OversizedRatio:        4,
		OversizedCPUMinCores:  0.5,
		OversizedMemoryMinMiB: 512,
	}
	if err := store.Save(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	got, err = store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
}

func TestWasteThresholdsValidate(t *testing.T) {
	valid := DefaultWasteThresholds()
	if err := valid.Validate(); err != nil {
		t.Fatalf("defaults should be valid: %v", err)
	}

	for name, mutate := range map[string]func(*WasteThresholds){
		"idle cpu zero":           func(v *WasteThresholds) { v.IdleCPUPercent = 0 },
		"idle memory too high":    func(v *WasteThresholds) { v.IdleMemoryPercent = 101 },
		"contended zero":          func(v *WasteThresholds) { v.ContendedPercent = 0 },
		"oversized ratio one":     func(v *WasteThresholds) { v.OversizedRatio = 1 },
		"negative cpu minimum":    func(v *WasteThresholds) { v.OversizedCPUMinCores = -1 },
		"negative memory minimum": func(v *WasteThresholds) { v.OversizedMemoryMinMiB = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			value := DefaultWasteThresholds()
			mutate(&value)
			if err := value.Validate(); err == nil {
				t.Fatalf("expected validation error for %+v", value)
			}
		})
	}
}
