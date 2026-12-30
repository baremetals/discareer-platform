package testkit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAssertJSONContract_MasksDynamicFieldsAndMatchesGolden(t *testing.T) {
	dir := t.TempDir()
	golden := filepath.Join(dir, "sample.golden.json")
	want := `{
  "email": "ada@discareer.co.uk",
  "id": 1,
  "latencyMs": "<dynamic:number>",
  "servedByPod": "<dynamic:string>"
}
`
	if err := os.WriteFile(golden, []byte(want), 0o644); err != nil {
		t.Fatalf("write golden: %v", err)
	}

	got := []byte(`{"id":1,"email":"ada@discareer.co.uk","servedByPod":"core-api-abc123","latencyMs":12.45}`)
	AssertJSONContract(t, got, golden, MaskString("servedByPod"), MaskNumber("latencyMs"))
}

func TestApplyFieldMask_RejectsMissingOrWrongType(t *testing.T) {
	cases := []struct {
		name string
		obj  map[string]any
		mask FieldMask
	}{
		{"missing key", map[string]any{"id": 1}, MaskString("servedByPod")},
		{"empty string", map[string]any{"servedByPod": "   "}, MaskString("servedByPod")},
		{"wrong type number", map[string]any{"latencyMs": "fast"}, MaskNumber("latencyMs")},
		{"wrong type bool", map[string]any{"active": 1}, MaskBool("active")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := applyFieldMask(tc.obj, tc.mask); err == nil {
				t.Fatalf("expected mask error for %s, got nil", tc.name)
			}
		})
	}
}
