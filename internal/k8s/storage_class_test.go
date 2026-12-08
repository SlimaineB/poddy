package k8s

import "testing"

func TestValidateStorageClass(t *testing.T) {
	m := &Manager{}

	if err := m.validateStorageClass(""); err != nil {
		t.Fatalf("empty class should be allowed: %v", err)
	}
	if err := m.validateStorageClass("fast"); err == nil {
		t.Fatal("explicit class should be rejected without an allowlist")
	}

	m.AllowedStorageClasses = []string{"fast", "slow"}
	if err := m.validateStorageClass("fast"); err != nil {
		t.Fatalf("allowlisted class rejected: %v", err)
	}
	if err := m.validateStorageClass("other"); err == nil {
		t.Fatal("class outside the allowlist should be rejected")
	}

	m.DefaultStorageClass = "default-class"
	if err := m.validateStorageClass("default-class"); err != nil {
		t.Fatalf("admin default class rejected: %v", err)
	}
	if err := m.validateStorageClass("other"); err == nil {
		t.Fatal("class outside the allowlist should still be rejected")
	}
}
