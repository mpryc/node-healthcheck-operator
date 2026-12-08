package controller

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	"github.com/medik8s/node-healthcheck-operator/v5/api/v1alpha1"
)

// The reference manifest is the operational contract for SBR BlockPerNode:
// NHC must watch SBRStorageUnhealthy=True only. This test catches an accidental
// Ready=False/Ready=Unknown addition, which would route network-only failures
// into SBR because NHC ORs unhealthy conditions.
func TestSBRBlockPerNodeReferenceManifest(t *testing.T) {
	path := filepath.Join("..", "..", "config", "samples",
		"remediation_v1alpha1_nodehealthcheck_sbr_blockpernode.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	nhc := &v1alpha1.NodeHealthCheck{}
	if err := yaml.Unmarshal(raw, nhc); err != nil {
		t.Fatal(err)
	}
	if len(nhc.Spec.UnhealthyConditions) != 1 {
		t.Fatalf("unhealthyConditions = %+v, want exactly one SBR condition", nhc.Spec.UnhealthyConditions)
	}
	condition := nhc.Spec.UnhealthyConditions[0]
	if condition.Type != corev1.NodeConditionType("SBRStorageUnhealthy") ||
		condition.Status != corev1.ConditionTrue ||
		condition.Duration != (metav1.Duration{Duration: 30 * time.Second}) {
		t.Fatalf("SBR condition = %+v", condition)
	}
	if nhc.Spec.MinHealthy == nil || nhc.Spec.MinHealthy.String() != "51%" {
		t.Fatalf("minHealthy = %v, want 51%%", nhc.Spec.MinHealthy)
	}
	if nhc.Spec.HealthyDelay == nil || nhc.Spec.HealthyDelay.Duration != 2*time.Minute {
		t.Fatalf("healthyDelay = %v, want 2m", nhc.Spec.HealthyDelay)
	}
	if nhc.Spec.StormCooldownDuration == nil || nhc.Spec.StormCooldownDuration.Duration != 10*time.Minute {
		t.Fatalf("stormCooldownDuration = %v, want 10m", nhc.Spec.StormCooldownDuration)
	}
	if len(nhc.Spec.EscalatingRemediations) != 0 {
		t.Fatalf("escalatingRemediations must be empty for BlockPerNode: %+v", nhc.Spec.EscalatingRemediations)
	}
	template := nhc.Spec.RemediationTemplate
	if template == nil ||
		template.APIVersion != "storage-based-remediation.medik8s.io/v1alpha1" ||
		template.Kind != "StorageBasedRemediationTemplate" ||
		template.Name != "sbr-block-per-node" ||
		template.Namespace != "sbr-system" {
		t.Fatalf("remediationTemplate = %+v", template)
	}
}
