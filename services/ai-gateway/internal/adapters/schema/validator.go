package schemaadapter

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"discareer.co.uk/ai-gateway/internal/domain"
)

const defaultMaxCacheEntries = 128

type cacheEntry struct {
	key    string
	schema *jsonschema.Schema
}

// Validator compiles and caches JSON Schemas with a strict byte cap and bounded LRU cache.
type Validator struct {
	mu         sync.Mutex
	maxEntries int
	order      *list.List
	entries    map[string]*list.Element
}

func NewValidator(maxEntries int) *Validator {
	if maxEntries <= 0 {
		maxEntries = defaultMaxCacheEntries
	}
	return &Validator{
		maxEntries: maxEntries,
		order:      list.New(),
		entries:    make(map[string]*list.Element, maxEntries),
	}
}

func (v *Validator) CacheLen() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.order.Len()
}

func (v *Validator) ValidateSchema(schemaJSON string) error {
	_, err := v.getOrCompile(schemaJSON)
	return err
}

func (v *Validator) ValidatePayload(schemaJSON string, payloadJSON string) error {
	compiled, err := v.getOrCompile(schemaJSON)
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader([]byte(payloadJSON)))
	if err != nil {
		return domain.NewError(domain.ErrSchemaViolation, "SCHEMA_VIOLATION", fmt.Sprintf("invalid json payload: %v", err))
	}
	if err := compiled.Validate(inst); err != nil {
		return domain.NewError(domain.ErrSchemaViolation, "SCHEMA_VIOLATION", err.Error())
	}
	return nil
}

func (v *Validator) getOrCompile(schemaJSON string) (*jsonschema.Schema, error) {
	if len(schemaJSON) == 0 {
		return nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", "json_schema is required")
	}
	if len(schemaJSON) > domain.MaxSchemaBytes {
		return nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("json_schema exceeds %d byte limit", domain.MaxSchemaBytes))
	}

	sum := sha256.Sum256([]byte(schemaJSON))
	key := hex.EncodeToString(sum[:])

	v.mu.Lock()
	if elem, ok := v.entries[key]; ok {
		v.order.MoveToFront(elem)
		compiled := elem.Value.(*cacheEntry).schema
		v.mu.Unlock()
		return compiled, nil
	}
	v.mu.Unlock()

	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader([]byte(schemaJSON)))
	if err != nil {
		return nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("invalid json_schema JSON: %v", err))
	}
	compiler := jsonschema.NewCompiler()
	resourceURI := fmt.Sprintf("urn:discareer:schema:%s", key)
	if err := compiler.AddResource(resourceURI, doc); err != nil {
		return nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("add json_schema resource: %v", err))
	}
	compiled, err := compiler.Compile(resourceURI)
	if err != nil {
		return nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("compile json_schema: %v", err))
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if elem, ok := v.entries[key]; ok {
		v.order.MoveToFront(elem)
		return elem.Value.(*cacheEntry).schema, nil
	}
	elem := v.order.PushFront(&cacheEntry{key: key, schema: compiled})
	v.entries[key] = elem
	for v.order.Len() > v.maxEntries {
		oldest := v.order.Back()
		if oldest == nil {
			break
		}
		v.order.Remove(oldest)
		delete(v.entries, oldest.Value.(*cacheEntry).key)
	}
	return compiled, nil
}
