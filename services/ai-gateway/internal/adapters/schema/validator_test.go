package schemaadapter

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"discareer.co.uk/ai-gateway/internal/domain"
)

func TestSchemaValidator_SizeCapAndBoundedCacheEviction(t *testing.T) {
	v := NewValidator(4)

	t.Run("rejects schema exceeding 64KB", func(t *testing.T) {
		huge := `{"type":"object","description":"` + strings.Repeat("a", domain.MaxSchemaBytes+10) + `"}`
		err := v.ValidateSchema(huge)
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for oversized schema, got %v", err)
		}
	})

	t.Run("validates payload against schema", func(t *testing.T) {
		s := `{"type":"object","required":["name","score"],"properties":{"name":{"type":"string"},"score":{"type":"number","minimum":0,"maximum":100}}}`
		if err := v.ValidatePayload(s, `{"name":"Ada","score":95}`); err != nil {
			t.Fatalf("expected valid payload, got %v", err)
		}
		if err := v.ValidatePayload(s, `{"name":"Ada","score":150}`); !errors.Is(err, domain.ErrSchemaViolation) {
			t.Fatalf("expected ErrSchemaViolation for out-of-range score, got %v", err)
		}
	})

	t.Run("evicts beyond bounded cache size safely under concurrency", func(t *testing.T) {
		var wg sync.WaitGroup
		for i := 0; i < 20; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				s := fmt.Sprintf(`{"type":"object","title":"schema-%d","properties":{"f%d":{"type":"string"}}}`, idx, idx)
				if err := v.ValidateSchema(s); err != nil {
					t.Errorf("unexpected error compiling schema %d: %v", idx, err)
				}
			}(i)
		}
		wg.Wait()
		if got := v.CacheLen(); got > 4 {
			t.Fatalf("expected bounded cache <= 4, got %d", got)
		}
	})
}
