package monitoring

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const (
	// DefaultWasteConfigMap stores portal-wide waste thresholds.
	DefaultWasteConfigMap = "poddy-monitoring"
	// WasteThresholdsKey is the ConfigMap key holding the JSON document.
	WasteThresholdsKey = "waste-thresholds.json"
)

// WasteThresholds controls when the FinOps report flags a workspace as idle,
// contended, or oversized. Values are deliberately percentages of the
// workspace request so they apply to every template.
type WasteThresholds struct {
	IdleCPUPercent        float64 `json:"idleCpuPercent"`
	IdleMemoryPercent     float64 `json:"idleMemoryPercent"`
	ContendedPercent      float64 `json:"contendedPercent"`
	OversizedRatio        float64 `json:"oversizedRatio"`
	OversizedCPUMinCores  float64 `json:"oversizedCpuMinCores"`
	OversizedMemoryMinMiB float64 `json:"oversizedMemoryMinMiB"`
}

// DefaultWasteThresholds returns the built-in thresholds used when no
// ConfigMap override exists.
func DefaultWasteThresholds() WasteThresholds {
	return WasteThresholds{
		IdleCPUPercent:        20,
		IdleMemoryPercent:     25,
		ContendedPercent:      110,
		OversizedRatio:        3,
		OversizedCPUMinCores:  0.25,
		OversizedMemoryMinMiB: 256,
	}
}

// Normalize fills unset percentage/ratio fields with defaults and clamps
// negative minimums. The API validates the normalized result before saving.
func (t WasteThresholds) Normalize() WasteThresholds {
	defaults := DefaultWasteThresholds()
	if t.IdleCPUPercent <= 0 {
		t.IdleCPUPercent = defaults.IdleCPUPercent
	}
	if t.IdleMemoryPercent <= 0 {
		t.IdleMemoryPercent = defaults.IdleMemoryPercent
	}
	if t.ContendedPercent <= 0 {
		t.ContendedPercent = defaults.ContendedPercent
	}
	if t.OversizedRatio <= 0 {
		t.OversizedRatio = defaults.OversizedRatio
	}
	if t.OversizedCPUMinCores < 0 {
		t.OversizedCPUMinCores = 0
	}
	if t.OversizedMemoryMinMiB < 0 {
		t.OversizedMemoryMinMiB = 0
	}
	return t
}

// Validate rejects values that would make the waste report nonsensical.
func (t WasteThresholds) Validate() error {
	values := []struct {
		name  string
		value float64
		min   float64
		max   float64
	}{
		{"idleCpuPercent", t.IdleCPUPercent, 1, 100},
		{"idleMemoryPercent", t.IdleMemoryPercent, 1, 100},
		{"contendedPercent", t.ContendedPercent, 1, 1000},
		{"oversizedRatio", t.OversizedRatio, 1.01, 100},
		{"oversizedCpuMinCores", t.OversizedCPUMinCores, 0, 1000},
		{"oversizedMemoryMinMiB", t.OversizedMemoryMinMiB, 0, 1024 * 1024},
	}
	for _, field := range values {
		if math.IsNaN(field.value) || math.IsInf(field.value, 0) {
			return fmt.Errorf("%s must be a finite number", field.name)
		}
		if field.value < field.min || field.value > field.max {
			return fmt.Errorf("%s must be between %g and %g", field.name, field.min, field.max)
		}
	}
	return nil
}

// WasteThresholdStore loads and saves portal-wide waste thresholds.
type WasteThresholdStore interface {
	Load(context.Context) (WasteThresholds, error)
	Save(context.Context, WasteThresholds) error
}

// WasteConfigMapStore stores waste thresholds in a Kubernetes ConfigMap so
// every portal replica observes the same values without a restart.
type WasteConfigMapStore struct {
	client    kubernetes.Interface
	namespace string
	name      string
	mu        sync.Mutex
}

// NewWasteConfigMapStore returns a ConfigMap-backed threshold store.
func NewWasteConfigMapStore(client kubernetes.Interface, namespace, name string) *WasteConfigMapStore {
	if strings.TrimSpace(name) == "" {
		name = DefaultWasteConfigMap
	}
	return &WasteConfigMapStore{client: client, namespace: namespace, name: name}
}

// Load returns the configured thresholds. A missing ConfigMap or key means
// the built-in defaults.
func (s *WasteConfigMapStore) Load(ctx context.Context) (WasteThresholds, error) {
	if s == nil || s.client == nil {
		return DefaultWasteThresholds(), nil
	}
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, s.name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return DefaultWasteThresholds(), nil
	}
	if err != nil {
		return WasteThresholds{}, err
	}
	raw := strings.TrimSpace(cm.Data[WasteThresholdsKey])
	if raw == "" {
		return DefaultWasteThresholds(), nil
	}
	var out WasteThresholds
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return WasteThresholds{}, fmt.Errorf("parse waste thresholds: %w", err)
	}
	return out.Normalize(), nil
}

// Save validates and writes the thresholds, creating the ConfigMap on first
// use and retrying conflicts from concurrent replicas.
func (s *WasteConfigMapStore) Save(ctx context.Context, thresholds WasteThresholds) error {
	thresholds = thresholds.Normalize()
	if err := thresholds.Validate(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(thresholds, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, s.name, metav1.GetOptions{})
		notFound := apierrors.IsNotFound(err)
		if err != nil && !notFound {
			return err
		}
		if notFound {
			_, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: s.name},
				Data:       map[string]string{WasteThresholdsKey: string(raw)},
			}, metav1.CreateOptions{})
			if apierrors.IsAlreadyExists(err) {
				return apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, s.name, err)
			}
			return err
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}
		cm.Data[WasteThresholdsKey] = string(raw)
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
}
