package templates

import (
	"strings"
	"testing"
)

func TestApplyDefaultsRejectsUnsafePods(t *testing.T) {
	cases := map[string]string{
		"privileged": `
  containers:
    - name: workspace
      securityContext:
        privileged: true
`,
		"hostNetwork": `
  hostNetwork: true
`,
		"hostPID": `
  hostPID: true
`,
		"hostIPC": `
  hostIPC: true
`,
		"priorityClass": `
  priorityClassName: system-node-critical
`,
		"sysctls": `
  securityContext:
    sysctls:
      - name: kernel.shm_rmid_forced
        value: "1"
`,
		"unconfinedSeccomp": `
  securityContext:
    seccompProfile:
      type: Unconfined
`,
		"crossTenantPVC": `
  volumes:
    - name: other
      persistentVolumeClaim:
        claimName: poddy-other
`,
		"hostPort": `
  containers:
    - name: workspace
      ports:
        - containerPort: 8080
          hostPort: 8080
`,
		"secretEnv": `
  containers:
    - name: workspace
      env:
        - name: LEAK
          valueFrom:
            secretKeyRef:
              name: other-workspace
              key: token
`,
		"secretEnvFrom": `
  containers:
    - name: workspace
      envFrom:
        - secretRef:
            name: other-workspace
`,
		"privilegedCapability": `
  containers:
    - name: workspace
      securityContext:
        capabilities:
          add:
            - SYS_ADMIN
`,
		"workspaceCapability": `
  containers:
    - name: workspace
      securityContext:
        capabilities:
          add:
            - SYS_RESOURCE
`,
		"procMount": `
  containers:
    - name: workspace
      securityContext:
        procMount: Unmasked
`,
		"initContainerPrivileged": `
  initContainers:
    - name: setup
      image: busybox
      securityContext:
        privileged: true
`,
	}

	for name, spec := range cases {
		t.Run(name, func(t *testing.T) {
			raw := "apiVersion: v1\nkind: Pod\nspec:\n" + spec
			if _, err := ApplyDefaults([]byte(raw), testData()); err == nil {
				t.Fatalf("expected unsafe pod to be rejected:\n%s", raw)
			} else if !strings.Contains(err.Error(), "unsafe pod template") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestApplyDefaultsAllowsPrivilegedWhenOptedIn(t *testing.T) {
	raw := []byte(`
apiVersion: v1
kind: Pod
spec:
  containers:
    - name: workspace
      securityContext:
        privileged: true
        capabilities:
          add:
            - SYS_ADMIN
`)
	data := testData()
	data.AllowPrivileged = true
	if _, err := ApplyDefaults(raw, data); err != nil {
		t.Fatal(err)
	}
}

func TestApplyDefaultsAllowsArbitraryVolumeSources(t *testing.T) {
	raw := []byte(`
apiVersion: v1
kind: Pod
spec:
  containers:
    - name: workspace
      volumeMounts:
        - name: host
          mountPath: /var/lib/host
        - name: projected
          mountPath: /var/run/projected
        - name: nfs
          mountPath: /mnt/nfs
        - name: csi
          mountPath: /mnt/csi
  volumes:
    - name: host
      hostPath:
        path: /var/lib/poddy
    - name: projected
      projected:
        sources:
          - secret:
              name: workspace-secret
    - name: nfs
      nfs:
        server: nfs.example.com
        path: /data
    - name: csi
      csi:
        driver: efs.csi.aws.com
        volumeHandle: fs-1234567890
`)
	if _, err := ApplyDefaults(raw, testData()); err != nil {
		t.Fatal(err)
	}
}

func TestApplyDefaultsAllowsServiceAccountAndToken(t *testing.T) {
	raw := []byte(`
apiVersion: v1
kind: Pod
spec:
  serviceAccountName: workspace-irsa
  automountServiceAccountToken: true
`)
	pod, err := ApplyDefaults(raw, testData())
	if err != nil {
		t.Fatal(err)
	}
	if pod.Spec.ServiceAccountName != "workspace-irsa" {
		t.Fatalf("serviceAccountName = %q", pod.Spec.ServiceAccountName)
	}
	if pod.Spec.AutomountServiceAccountToken == nil || !*pod.Spec.AutomountServiceAccountToken {
		t.Fatal("automountServiceAccountToken = false")
	}
}

func TestApplyDefaultsAllowsSecretAndCustomPVC(t *testing.T) {
	raw := []byte(`
apiVersion: v1
kind: Pod
spec:
  containers:
    - name: workspace
      volumeMounts:
        - name: secret
          mountPath: /secrets/token
        - name: dataset
          mountPath: /datasets
  volumes:
    - name: secret
      secret:
        secretName: workspace-secret
    - name: dataset
      persistentVolumeClaim:
        claimName: shared-datasets
`)
	if _, err := ApplyDefaults(raw, testData()); err != nil {
		t.Fatal(err)
	}
}

func TestApplyDefaultsEnforcesSecretAllowlist(t *testing.T) {
	raw := []byte(`
apiVersion: v1
kind: Pod
spec:
  containers:
    - name: workspace
      volumeMounts:
        - name: secret
          mountPath: /secrets/token
  volumes:
    - name: secret
      secret:
        secretName: workspace-secret
`)
	data := testData()
	data.AllowedSecrets = []string{"other-secret"}
	if _, err := ApplyDefaults(raw, data); err == nil || !strings.Contains(err.Error(), "not in allowedSecrets") {
		t.Fatalf("expected secret allowlist rejection, got %v", err)
	}
	data.AllowedSecrets = []string{"workspace-secret"}
	if _, err := ApplyDefaults(raw, data); err != nil {
		t.Fatal(err)
	}
	data.AllowedSecrets = []string{}
	if _, err := ApplyDefaults(raw, data); err == nil {
		t.Fatal("empty allowlist must deny all secret volumes")
	}
}

func TestApplyDefaultsAllowsOwnPVC(t *testing.T) {
	raw := []byte(`
apiVersion: v1
kind: Pod
spec:
  containers:
    - name: workspace
      volumeMounts:
        - name: data
          mountPath: /data
  volumes:
    - name: data
      persistentVolumeClaim:
        claimName: poddy-app
`)
	pod, err := ApplyDefaults(raw, testData())
	if err != nil {
		t.Fatal(err)
	}
	if len(pod.Spec.Volumes) != 2 {
		t.Fatalf("volumes = %+v", pod.Spec.Volumes)
	}
}
