package testkit

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "update golden JSON contract files")

type JSONKind int

const (
	KindAny JSONKind = iota
	KindString
	KindNumber
	KindBool
)

// FieldMask describes a dynamic JSON field (dot-separated path) whose presence and JSON type
// are verified before normalizing its value to a deterministic sentinel for golden comparison.
type FieldMask struct {
	Path string
	Kind JSONKind
}

func MaskString(path string) FieldMask { return FieldMask{Path: path, Kind: KindString} }
func MaskNumber(path string) FieldMask { return FieldMask{Path: path, Kind: KindNumber} }
func MaskBool(path string) FieldMask   { return FieldMask{Path: path, Kind: KindBool} }

// AssertJSONContract verifies that gotBody matches goldenPath after asserting & masking dynamic fields.
func AssertJSONContract(t *testing.T, gotBody []byte, goldenPath string, masks ...FieldMask) {
	t.Helper()

	var parsed any
	if err := json.Unmarshal(gotBody, &parsed); err != nil {
		t.Fatalf("response body is not valid JSON: %v\nraw: %s", err, string(gotBody))
	}

	if len(masks) > 0 {
		root, ok := parsed.(map[string]any)
		if !ok {
			t.Fatalf("expected top-level JSON object for field masking, got %T", parsed)
		}
		for _, m := range masks {
			if err := applyFieldMask(root, m); err != nil {
				t.Fatalf("dynamic field mask %q failed: %v", m.Path, err)
			}
		}
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(parsed); err != nil {
		t.Fatalf("marshal canonical JSON: %v", err)
	}
	got := buf.String()

	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatalf("create golden dir: %v", err)
		}
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden file %s: %v", goldenPath, err)
		}
		return
	}

	wantBytes, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden file %s (run with -update to create): %v", goldenPath, err)
	}
	want := string(wantBytes)
	if got != want {
		t.Fatalf("JSON contract mismatch for %s:\n--- want ---\n%s--- got ---\n%s", goldenPath, want, got)
	}
}

func applyFieldMask(root map[string]any, mask FieldMask) error {
	parts := strings.Split(mask.Path, ".")
	curr := root
	for i := 0; i < len(parts)-1; i++ {
		next, ok := curr[parts[i]]
		if !ok {
			return fmt.Errorf("missing parent key %q", parts[i])
		}
		nextMap, ok := next.(map[string]any)
		if !ok {
			return fmt.Errorf("parent key %q is %T, expected JSON object", parts[i], next)
		}
		curr = nextMap
	}

	leaf := parts[len(parts)-1]
	val, exists := curr[leaf]
	if !exists {
		return fmt.Errorf("expected key %q to exist", mask.Path)
	}

	switch mask.Kind {
	case KindString:
		s, ok := val.(string)
		if !ok {
			return fmt.Errorf("expected string, got %T", val)
		}
		if strings.TrimSpace(s) == "" {
			return fmt.Errorf("expected non-empty string")
		}
		curr[leaf] = "<dynamic:string>"
	case KindNumber:
		if _, ok := val.(float64); !ok {
			return fmt.Errorf("expected number, got %T", val)
		}
		curr[leaf] = "<dynamic:number>"
	case KindBool:
		if _, ok := val.(bool); !ok {
			return fmt.Errorf("expected bool, got %T", val)
		}
		curr[leaf] = "<dynamic:bool>"
	default:
		curr[leaf] = "<dynamic>"
	}
	return nil
}
