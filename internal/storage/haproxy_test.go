package storage

import "testing"

func TestHAProxyIgnoreErrorsCompatibility(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		for _, override := range []*bool{nil, new(false), new(true)} {
			proxy := HAProxyTarget{IgnoreErrors: override}
			want := fallback
			if override != nil {
				want = *override
			}
			if proxy.IgnoreErrorsEnabled(fallback) != want {
				t.Fatalf("fallback=%v override=%v", fallback, override)
			}
		}
	}
}

func TestReleasePolicyNormalizationPreservesSnapshot(t *testing.T) {
	policy := true
	original := ReleaseTarget{HAProxyTargets: []ReleaseHAProxy{{HAProxyTarget: HAProxyTarget{ServerID: 1, IgnoreErrors: &policy}}}}
	normalized := original
	normalized.NormalizeHAProxies()
	if normalized.HAProxyTargets[0].IgnoreErrors != nil || original.HAProxyTargets[0].IgnoreErrors == nil {
		t.Fatal("comparison changed source snapshot")
	}
}
